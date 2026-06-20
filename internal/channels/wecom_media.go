package channels

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
)

const weComMaxInboundImageBytes = 10 * 1024 * 1024

func (w *WeCom) resolveImageDataURL(ctx context.Context, image weComImage) (string, error) {
	if image.URL == "" {
		return "", errors.New("image message missing download url")
	}
	data, filename, err := w.downloadWeComMedia(ctx, image.URL, image.AESKey)
	if err != nil {
		return "", fmt.Errorf("读取图片失败: %w", err)
	}
	if len(data) == 0 {
		return "", errors.New("图片为空")
	}
	if len(data) > weComMaxInboundImageBytes {
		return "", fmt.Errorf("图片超过 10MB，请发送更小的图片。")
	}
	contentType := http.DetectContentType(data)
	if !strings.HasPrefix(contentType, "image/") {
		if extType := mime.TypeByExtension(strings.ToLower(filepath.Ext(filename))); strings.HasPrefix(extType, "image/") {
			contentType = extType
		}
	}
	if !strings.HasPrefix(contentType, "image/") {
		return "", errors.New("暂不支持该图片格式，请发送 JPG 或 PNG 图片。")
	}
	return "data:" + contentType + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func (w *WeCom) downloadWeComMedia(ctx context.Context, rawURL, aesKey string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := w.httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, weComMaxInboundImageBytes+aes.BlockSize+1024)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", err
	}
	if aesKey != "" {
		data, err = decryptWeComMedia(data, aesKey)
		if err != nil {
			return nil, "", err
		}
	}
	return data, filenameFromDisposition(resp.Header.Get("Content-Disposition")), nil
}

func decryptWeComMedia(encrypted []byte, aesKey string) ([]byte, error) {
	if len(encrypted) == 0 {
		return nil, errors.New("empty ciphertext")
	}
	key, err := decodeWeComAESKey(aesKey)
	if err != nil {
		return nil, fmt.Errorf("decode aeskey: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("invalid aeskey length %d", len(key))
	}
	if len(encrypted)%aes.BlockSize != 0 {
		return nil, errors.New("ciphertext is not AES block aligned")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(encrypted))
	mode := cipher.NewCBCDecrypter(block, key[:aes.BlockSize])
	mode.CryptBlocks(plain, encrypted)
	return stripWeComPKCS7Padding(plain)
}

func stripWeComPKCS7Padding(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty plaintext")
	}
	pad := int(data[len(data)-1])
	if pad < 1 || pad > 32 || pad > len(data) {
		return nil, fmt.Errorf("invalid padding value %d", pad)
	}
	padding := data[len(data)-pad:]
	if !bytes.Equal(padding, bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, errors.New("invalid padding bytes")
	}
	return data[:len(data)-pad], nil
}

func decodeWeComAESKey(aesKey string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(aesKey)
	if err == nil {
		return key, nil
	}
	if key, rawErr := base64.RawStdEncoding.DecodeString(aesKey); rawErr == nil {
		return key, nil
	}
	return nil, err
}

func filenameFromDisposition(disposition string) string {
	if disposition == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(disposition)
	if err != nil {
		return ""
	}
	if v := params["filename*"]; v != "" {
		return v
	}
	return params["filename"]
}
