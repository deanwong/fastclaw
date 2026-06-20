package channels

import (
	"encoding/json"
	"time"
)

const (
	weComDefaultWSURL       = "wss://openws.work.weixin.qq.com"
	weComChannelName        = "wecom"
	weComCmdSubscribe       = "aibot_subscribe"
	weComCmdPing            = "ping"
	weComCmdCallback        = "aibot_msg_callback"
	weComCmdEventCallback   = "aibot_event_callback"
	weComCmdRespondMsg      = "aibot_respond_msg"
	weComCmdSendMsg         = "aibot_send_msg"
	weComMsgText            = "text"
	weComMsgImage           = "image"
	weComMsgMixed           = "mixed"
	weComMsgVoice           = "voice"
	weComMsgFile            = "file"
	weComEventDisconnected  = "disconnected_event"
	weComHeartbeatInterval  = 30 * time.Second
	weComWriteTimeout       = 15 * time.Second
	weComInboundSendTimeout = 10 * time.Second
	weComReconnectBaseDelay = 2 * time.Second
	weComReconnectMaxDelay  = 60 * time.Second
)

type weComFrame struct {
	Cmd     string            `json:"cmd,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    json.RawMessage   `json:"body,omitempty"`
	ErrCode int               `json:"errcode,omitempty"`
	ErrMsg  string            `json:"errmsg,omitempty"`
}

type weComMessage struct {
	MsgID      string          `json:"msgid"`
	AIBotID    string          `json:"aibotid"`
	ChatID     string          `json:"chatid,omitempty"`
	ChatType   string          `json:"chattype"`
	From       weComSender     `json:"from"`
	CreateTime int64           `json:"create_time,omitempty"`
	MsgType    string          `json:"msgtype"`
	Text       *weComText      `json:"text,omitempty"`
	Image      *weComImage     `json:"image,omitempty"`
	Mixed      *weComMixed     `json:"mixed,omitempty"`
	Voice      *weComVoice     `json:"voice,omitempty"`
	File       *weComFile      `json:"file,omitempty"`
	Raw        json.RawMessage `json:"-"`
}

type weComSender struct {
	UserID string `json:"userid"`
}

type weComText struct {
	Content string `json:"content"`
}

type weComImage struct {
	URL    string `json:"url"`
	AESKey string `json:"aeskey,omitempty"`
}

type weComFile struct {
	URL    string `json:"url"`
	AESKey string `json:"aeskey,omitempty"`
}

type weComVoice struct {
	Content string `json:"content"`
}

type weComMixed struct {
	MsgItem []weComMixedItem `json:"msg_item"`
}

type weComMixedItem struct {
	MsgType string      `json:"msgtype"`
	Text    *weComText  `json:"text,omitempty"`
	Image   *weComImage `json:"image,omitempty"`
}

type weComEventMessage struct {
	MsgID    string          `json:"msgid"`
	AIBotID  string          `json:"aibotid"`
	ChatID   string          `json:"chatid,omitempty"`
	ChatType string          `json:"chattype,omitempty"`
	From     weComSender     `json:"from"`
	MsgType  string          `json:"msgtype"`
	Event    json.RawMessage `json:"event"`
}
