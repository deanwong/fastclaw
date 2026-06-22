package gateway

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"mime"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fastclaw-ai/fastclaw/internal/agent"
	"github.com/fastclaw-ai/fastclaw/internal/bus"
	"github.com/fastclaw-ai/fastclaw/internal/logx"
)

const (
	visionImageMaxEdge     = 2048
	visionImageJPEGQuality = 82
)

func (g *Gateway) materializeInboundAttachments(ctx context.Context, ag *agent.Agent, msg bus.InboundMessage) bus.InboundMessage {
	if ag == nil || (len(msg.Attachments) == 0 && msg.PhotoURL == "" && len(msg.PhotoURLs) == 0) {
		return msg
	}
	atts := make([]agent.Attachment, 0, len(msg.Attachments)+len(msg.PhotoURLs)+1)
	promotedPhotoURLs := make([]string, 0)
	for _, item := range msg.Attachments {
		if len(item.Bytes) == 0 {
			continue
		}
		contentType := attachmentContentType(item)
		dataURL := makeDataURL(contentType, item.Bytes)
		if imageContentType := attachmentImageContentType(item, contentType); imageContentType != "" {
			if imageContentType != contentType {
				dataURL = makeDataURL(imageContentType, item.Bytes)
			}
			visionURL := dataURL
			if compressedURL, err := compressedVisionImageDataURL(item.Bytes); err == nil {
				visionURL = compressedURL
			}
			promotedPhotoURLs = append(promotedPhotoURLs, visionURL)
		}
		atts = append(atts, agent.Attachment{
			URL:  dataURL,
			Name: item.Filename,
		})
	}
	imageURLs := make([]string, 0, len(msg.PhotoURLs)+1)
	if msg.PhotoURL != "" {
		imageURLs = append(imageURLs, msg.PhotoURL)
	}
	imageURLs = append(imageURLs, msg.PhotoURLs...)
	visionPhotoURLs := make([]string, 0, len(imageURLs)+len(promotedPhotoURLs))
	for _, u := range imageURLs {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		atts = append(atts, agent.Attachment{URL: u})
		visionPhotoURLs = append(visionPhotoURLs, prepareVisionImageURL(u))
	}
	visionPhotoURLs = append(visionPhotoURLs, promotedPhotoURLs...)
	msg.PhotoURL = ""
	msg.PhotoURLs = visionPhotoURLs
	msg.Attachments = nil
	if len(atts) == 0 {
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了附件，但内容为空，未写入 workspace。")
		return msg
	}
	sess := ag.Sessions().Get(msg.Channel, msg.AccountID, msg.ChatID, msg.ProjectID)
	paths, err := ag.WriteSessionAttachments(ctx, sess.SessionKey(), msg.ProjectID, atts)
	if err != nil {
		logx.Warn(ctx, "inbound attachment materialize failed",
			"agent", ag.Name(), "channel", msg.Channel, "chat_id", msg.ChatID, "error", err)
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了附件，但写入 workspace 失败，当前无法读取。")
		return msg
	}
	if len(paths) == 0 {
		msg.Text = appendInboundAttachmentNote(msg.Text, "用户上传了附件，但未成功写入 workspace。")
		return msg
	}
	msg.Text = appendInboundAttachmentNote(msg.Text, inboundAttachmentPathsNote(paths))
	return msg
}

func attachmentContentType(item bus.MediaItem) string {
	contentType := strings.TrimSpace(item.ContentType)
	if contentType != "" {
		return contentType
	}
	if detected := http.DetectContentType(item.Bytes); detected != "" {
		return detected
	}
	return "application/octet-stream"
}

func attachmentImageContentType(item bus.MediaItem, contentType string) string {
	for _, candidate := range []string{
		contentType,
		http.DetectContentType(item.Bytes),
		mime.TypeByExtension(strings.ToLower(filepath.Ext(item.Filename))),
	} {
		mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(candidate))
		if err != nil {
			mediaType = strings.TrimSpace(candidate)
		}
		mediaType = strings.ToLower(mediaType)
		if strings.HasPrefix(mediaType, "image/") {
			return mediaType
		}
	}
	return ""
}

func prepareVisionImageURL(rawURL string) string {
	if !strings.HasPrefix(rawURL, "data:") || !strings.HasPrefix(dataURLMediaType(rawURL), "image/") {
		return rawURL
	}
	data, _, err := decodeDataURL(rawURL)
	if err != nil {
		return rawURL
	}
	compressed, err := compressedVisionImageDataURL(data)
	if err != nil {
		return rawURL
	}
	return compressed
}

func compressedVisionImageDataURL(data []byte) (string, error) {
	compressed, err := compressVisionImageJPEG(data)
	if err != nil {
		return "", err
	}
	return makeDataURL("image/jpeg", compressed), nil
}

func compressVisionImageJPEG(data []byte) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	src := img.Bounds()
	w, h := scaledDimensions(src.Dx(), src.Dy(), visionImageMaxEdge)
	dst := scaleImageOverWhite(img, src, w, h)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: visionImageJPEGQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func scaleImageOverWhite(img image.Image, src image.Rectangle, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		sy := src.Min.Y + y*src.Dy()/h
		for x := 0; x < w; x++ {
			sx := src.Min.X + x*src.Dx()/w
			dst.SetRGBA(x, y, overWhite(img.At(sx, sy)))
		}
	}
	return dst
}

func overWhite(c color.Color) color.RGBA {
	r, g, b, a := c.RGBA()
	return color.RGBA{
		R: uint8(min(r+(0xffff-a), 0xffff) >> 8),
		G: uint8(min(g+(0xffff-a), 0xffff) >> 8),
		B: uint8(min(b+(0xffff-a), 0xffff) >> 8),
		A: 255,
	}
}

func scaledDimensions(w, h, maxEdge int) (int, int) {
	if w <= 0 || h <= 0 {
		return 1, 1
	}
	if w <= maxEdge && h <= maxEdge {
		return w, h
	}
	if w >= h {
		return maxEdge, max(1, h*maxEdge/w)
	}
	return max(1, w*maxEdge/h), maxEdge
}

func dataURLMediaType(dataURL string) string {
	if !strings.HasPrefix(dataURL, "data:") {
		return ""
	}
	rest := dataURL[len("data:"):]
	commaIdx := strings.IndexByte(rest, ',')
	if commaIdx < 0 {
		return ""
	}
	for _, part := range strings.Split(rest[:commaIdx], ";") {
		if strings.Contains(part, "/") {
			mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err == nil {
				return strings.ToLower(mediaType)
			}
			return strings.ToLower(strings.TrimSpace(part))
		}
	}
	return "application/octet-stream"
}

func makeDataURL(contentType string, data []byte) string {
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func inboundAttachmentPathsNote(paths []string) string {
	var b strings.Builder
	b.WriteString("用户上传了附件，可在 workspace 中读取：")
	for _, p := range paths {
		p = strings.TrimPrefix(p, "/")
		if p == "" {
			continue
		}
		b.WriteString("\n- /workspace/")
		b.WriteString(p)
	}
	return b.String()
}

func appendInboundAttachmentNote(text, note string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return note
	}
	return text + "\n\n" + note
}
