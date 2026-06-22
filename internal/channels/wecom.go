package channels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

// WeCom implements the Channel interface for WeCom intelligent robots over
// the official WebSocket long-connection protocol.
type WeCom struct {
	bus       *bus.MessageBus
	accountID string
	botID     string
	secret    string
	wsURL     string

	httpClient *http.Client

	mu      sync.RWMutex
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func NewWeCom(botID, secret, wsURL, accountID string, mb *bus.MessageBus) (*WeCom, error) {
	botID = strings.TrimSpace(botID)
	secret = strings.TrimSpace(secret)
	if botID == "" || secret == "" {
		return nil, errors.New("wecom: botID and secret required")
	}
	if accountID == "" {
		accountID = botID
	}
	if wsURL == "" {
		wsURL = weComDefaultWSURL
	}
	return &WeCom{
		bus:        mb,
		accountID:  accountID,
		botID:      botID,
		secret:     secret,
		wsURL:      wsURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}, nil
}

func (w *WeCom) Name() string        { return weComChannelName }
func (w *WeCom) AccountID() string   { return w.accountID }
func (w *WeCom) BotUsername() string { return w.botID }

func (w *WeCom) Start(ctx context.Context) error {
	backoff := weComReconnectBaseDelay
	for {
		if ctx.Err() != nil {
			return nil
		}
		connected, err := w.run(ctx)
		w.setConn(nil)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			logx.Warn(ctx, "wecom connection stopped", "bot", w.botID, "error", err)
		}
		if connected {
			backoff = weComReconnectBaseDelay
		}
		if !sleepOrDone(ctx, backoff) {
			return nil
		}
		if !connected {
			backoff *= 2
			if backoff > weComReconnectMaxDelay {
				backoff = weComReconnectMaxDelay
			}
		}
	}
}

func (w *WeCom) run(ctx context.Context) (bool, error) {
	dialer := websocket.DefaultDialer
	conn, _, err := dialer.DialContext(ctx, w.wsURL, nil)
	if err != nil {
		return false, fmt.Errorf("dial: %w", err)
	}
	w.setConn(conn)
	defer conn.Close()

	if err := w.sendSubscribe(ctx); err != nil {
		return false, err
	}
	logx.Info(ctx, "wecom websocket connected", "bot", w.botID)
	connected := true

	ctxDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-ctxDone:
		}
	}()
	defer close(ctxDone)

	heartbeatDone := make(chan struct{})
	go w.heartbeatLoop(ctx, heartbeatDone)
	defer close(heartbeatDone)

	for {
		select {
		case <-ctx.Done():
			return connected, nil
		default:
		}
		_, data, err := conn.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return connected, nil
			}
			return connected, fmt.Errorf("read: %w", err)
		}
		if err := w.handleFrame(ctx, data); err != nil {
			return connected, err
		}
	}
}

func (w *WeCom) sendSubscribe(ctx context.Context) error {
	body := map[string]string{"bot_id": w.botID, "secret": w.secret}
	return w.writeFrame(ctx, weComFrame{
		Cmd:     weComCmdSubscribe,
		Headers: map[string]string{"req_id": uuid.NewString()},
		Body:    mustJSON(body),
	})
}

func (w *WeCom) heartbeatLoop(ctx context.Context, done <-chan struct{}) {
	ticker := time.NewTicker(weComHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case <-ticker.C:
			if err := w.writeFrame(ctx, weComFrame{
				Cmd:     weComCmdPing,
				Headers: map[string]string{"req_id": uuid.NewString()},
			}); err != nil {
				logx.Warn(ctx, "wecom heartbeat failed", "bot", w.botID, "error", err)
			}
		}
	}
}

func (w *WeCom) handleFrame(ctx context.Context, data []byte) error {
	var frame weComFrame
	if err := json.Unmarshal(data, &frame); err != nil {
		logx.Warn(ctx, "wecom frame parse failed", "bot", w.botID, "error", err)
		return nil
	}
	if frame.ErrCode != 0 {
		logx.Warn(ctx, "wecom frame error", "bot", w.botID, "cmd", frame.Cmd, "code", frame.ErrCode, "msg", frame.ErrMsg)
		return nil
	}
	switch frame.Cmd {
	case "", weComCmdPing:
		return nil
	case weComCmdCallback:
		w.handleMessage(ctx, frame)
	case weComCmdEventCallback:
		return w.handleEvent(ctx, frame)
	default:
		logx.Debug(ctx, "wecom unknown frame", "bot", w.botID, "cmd", frame.Cmd)
	}
	return nil
}

func (w *WeCom) handleMessage(ctx context.Context, frame weComFrame) {
	var msg weComMessage
	if err := json.Unmarshal(frame.Body, &msg); err != nil {
		logx.Warn(ctx, "wecom message parse failed", "bot", w.botID, "error", err)
		return
	}
	msg.Raw = frame.Body
	in, err := w.inboundFromMessage(ctx, frame, msg)
	if err != nil {
		logx.Warn(ctx, "wecom message unsupported", "bot", w.botID, "msgid", msg.MsgID, "error", err)
		w.replyUnsupported(ctx, frame, err.Error())
		return
	}
	if err := w.enqueueInbound(ctx, in); err != nil {
		logx.Warn(ctx, "wecom inbound queue full, dropping message", "bot", w.botID, "msgid", msg.MsgID)
	}
}

func (w *WeCom) inboundFromMessage(ctx context.Context, frame weComFrame, msg weComMessage) (bus.InboundMessage, error) {
	text, images, attachments, err := w.extractMessageContent(ctx, msg)
	if err != nil {
		return bus.InboundMessage{}, err
	}
	chatID := msg.ChatID
	if chatID == "" {
		chatID = msg.From.UserID
	}
	peerKind := "dm"
	if msg.ChatType == "group" {
		peerKind = "group"
	}
	mentions := w.mentionsForMessage(msg)
	return bus.InboundMessage{
		Channel:     weComChannelName,
		AccountID:   w.accountID,
		ChatID:      chatID,
		UserID:      msg.From.UserID,
		MessageID:   msg.MsgID,
		Text:        text,
		PeerKind:    peerKind,
		Mentions:    mentions,
		PhotoURLs:   images,
		Attachments: attachments,
		ChannelData: map[string]string{"wecom.req_id": frame.Headers["req_id"]},
	}, nil
}

func (w *WeCom) extractMessageContent(ctx context.Context, msg weComMessage) (string, []string, []bus.MediaItem, error) {
	switch msg.MsgType {
	case weComMsgText:
		if msg.Text == nil {
			return "", nil, nil, errors.New("text message missing text body")
		}
		return msg.Text.Content, nil, nil, nil
	case weComMsgImage:
		if msg.Image == nil {
			return "", nil, nil, errors.New("image message missing image body")
		}
		u, err := w.resolveImageDataURL(ctx, *msg.Image)
		return "", []string{u}, nil, err
	case weComMsgMixed:
		return w.extractMixedContent(ctx, msg.Mixed)
	case weComMsgFile:
		if msg.File == nil {
			return "", nil, nil, errors.New("file message missing file body")
		}
		item, err := w.resolveFileAttachment(ctx, *msg.File)
		if err != nil {
			return "", nil, nil, err
		}
		return "", nil, []bus.MediaItem{item}, nil
	case weComMsgVoice:
		return "", nil, nil, errors.New("暂不支持语音输入，请发送文字、图片或文件。")
	default:
		return "", nil, nil, fmt.Errorf("暂不支持 %s 类型消息，请发送文字、图片或文件。", msg.MsgType)
	}
}

func (w *WeCom) extractMixedContent(ctx context.Context, mixed *weComMixed) (string, []string, []bus.MediaItem, error) {
	if mixed == nil {
		return "", nil, nil, errors.New("mixed message missing mixed body")
	}
	var textParts []string
	var images []string
	for _, item := range mixed.MsgItem {
		switch item.MsgType {
		case weComMsgText:
			if item.Text != nil && item.Text.Content != "" {
				textParts = append(textParts, item.Text.Content)
			}
		case weComMsgImage:
			if item.Image == nil {
				continue
			}
			u, err := w.resolveImageDataURL(ctx, *item.Image)
			if err != nil {
				return "", nil, nil, err
			}
			images = append(images, u)
		}
	}
	return strings.Join(textParts, "\n"), images, nil, nil
}

func (w *WeCom) handleEvent(ctx context.Context, frame weComFrame) error {
	var ev weComEventMessage
	if err := json.Unmarshal(frame.Body, &ev); err != nil {
		logx.Warn(ctx, "wecom event parse failed", "bot", w.botID, "error", err)
		return nil
	}
	var event struct {
		EventType string `json:"eventtype"`
	}
	_ = json.Unmarshal(ev.Event, &event)
	if event.EventType == weComEventDisconnected {
		return errors.New("wecom connection replaced by another connection")
	}
	return nil
}

func (w *WeCom) replyUnsupported(ctx context.Context, frame weComFrame, text string) {
	reqID := frame.Headers["req_id"]
	if reqID == "" {
		return
	}
	if err := w.SendStreamReply(ctx, reqID, uuid.NewString(), "", text, true); err != nil {
		logx.Warn(ctx, "wecom unsupported reply failed", "bot", w.botID, "error", err)
	}
}

func (w *WeCom) Send(chatID, text string) error {
	return w.SendMessage(bus.OutboundMessage{ChatID: chatID, Text: text})
}

func (w *WeCom) SendMessage(msg bus.OutboundMessage) error {
	if strings.TrimSpace(msg.Text) == "" {
		return nil
	}
	body := map[string]any{
		"chatid":  msg.ChatID,
		"msgtype": "markdown",
		"markdown": map[string]string{
			"content": msg.Text,
		},
	}
	return w.writeFrame(context.Background(), weComFrame{
		Cmd:     weComCmdSendMsg,
		Headers: map[string]string{"req_id": uuid.NewString()},
		Body:    mustJSON(body),
	})
}

func (w *WeCom) SendStreamReply(ctx context.Context, reqID, streamID, _ string, text string, finish bool) error {
	if reqID == "" || streamID == "" {
		return errors.New("wecom stream reply requires reqID and streamID")
	}
	body := map[string]any{
		"msgtype": "stream",
		"stream": map[string]any{
			"id":      streamID,
			"finish":  finish,
			"content": text,
		},
	}
	return w.writeFrame(ctx, weComFrame{
		Cmd:     weComCmdRespondMsg,
		Headers: map[string]string{"req_id": reqID},
		Body:    mustJSON(body),
	})
}

func (w *WeCom) SendTyping(string) error { return nil }

func (w *WeCom) writeFrame(ctx context.Context, frame weComFrame) error {
	conn := w.currentConn()
	if conn == nil {
		return errors.New("wecom websocket is not connected")
	}
	w.writeMu.Lock()
	defer w.writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(weComWriteTimeout))
	if err := conn.WriteJSON(frame); err != nil {
		return err
	}
	return nil
}

func (w *WeCom) currentConn() *websocket.Conn {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.conn
}

func (w *WeCom) setConn(conn *websocket.Conn) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.conn = conn
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

var _ Channel = (*WeCom)(nil)
var _ StreamingReplyChannel = (*WeCom)(nil)
