// Package probe is shared by the kernel and its disposable HTTP client.
// Docker stores argv and stdout. Keep both opaque even for synthetic logins.
package probe

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const MaxBody = 2 << 20
const Origin = "http://service:8080"

type Request struct {
	Method, Path string
	Header       http.Header
	Body         []byte
}
type Response struct {
	Status     int
	Header     http.Header
	Body       []byte
	Incomplete bool
}

func (r Request) Do(ctx context.Context) (Response, error) {
	u, err := url.ParseRequestURI(r.Path)
	if err != nil || !strings.HasPrefix(r.Path, "/") || u.Host != "" || u.IsAbs() {
		return Response{}, errors.New("invalid route")
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, Origin+r.Path, bytes.NewReader(r.Body))
	if err != nil {
		return Response{}, err
	}
	req.Header = r.Header.Clone()
	transport := &http.Transport{DisableCompression: true, DisableKeepAlives: true, MaxResponseHeaderBytes: 32 << 10}
	client := http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return Response{}, err
	}
	return Response{resp.StatusCode, resp.Header, b[:min(MaxBody, len(b))], len(b) > MaxBody}, nil
}

func Channel(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func Seal(c cipher.AEAD, b, additional []byte) string {
	return base64.RawStdEncoding.EncodeToString(c.Seal(nil, nil, b, additional))
}
func Open(c cipher.AEAD, s string, additional []byte) ([]byte, error) {
	b, err := base64.RawStdEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return c.Open(nil, nil, b, additional)
}
