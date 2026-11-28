// Package wstest はテスト用の小さな WebSocket クライアント（ブラウザと同じくマスクして送る）。本番のコードからは使わない。
package wstest

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	Conn net.Conn
	r    *bufio.Reader
}

// Dial は httptest のサーバー（http://...）のパスに、Origin を付けてつなぐ。101 以外なら状態コードをエラーにする。
func Dial(serverURL, path, origin string) (*Client, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(context.Background(), "tcp", u.Host)
	if err != nil {
		return nil, err
	}
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\nOrigin: %s\r\n\r\n",
		path, u.Host, base64.StdEncoding.EncodeToString(key), origin)
	if _, err := c.Write([]byte(req)); err != nil {
		return nil, err
	}
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		return nil, err
	}
	_ = resp.Body.Close() // 101 の本文は空（このあとの読み込みは br から）
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = c.Close()
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	return &Client{Conn: c, r: br}, nil
}

// Send はマスクしたフレームを1つ送る。
func (c *Client) Send(op byte, payload []byte) error {
	hdr := []byte{0x80 | op}
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, 0x80|byte(n)) //nolint:gosec // n < 126
	case n <= 0xFFFF:
		hdr = append(hdr, 0x80|126, byte(n>>8), byte(n)) //nolint:gosec // n <= 0xFFFF
	default:
		hdr = append(hdr, 0x80|127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	mask := []byte{1, 2, 3, 4}
	body := make([]byte, len(payload))
	for i := range payload {
		body[i] = payload[i] ^ mask[i%4]
	}
	_, err := c.Conn.Write(append(append(hdr, mask...), body...))
	return err
}

func (c *Client) SendText(s string) error { return c.Send(0x1, []byte(s)) }

// Read は次のフレームを読む（サーバーからはマスクなし・125 バイトを超える長さにも対応）。
func (c *Client) Read(timeout time.Duration) (op byte, payload []byte, err error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(timeout))
	var h [2]byte
	if _, err := io.ReadFull(c.r, h[:]); err != nil {
		return 0, nil, err
	}
	if h[1]&0x80 != 0 {
		return 0, nil, errors.New("server frame must not be masked")
	}
	n := uint64(h[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		_, _ = io.ReadFull(c.r, b[:])
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		_, _ = io.ReadFull(c.r, b[:])
		n = binary.BigEndian.Uint64(b[:])
	}
	payload = make([]byte, n)
	_, err = io.ReadFull(c.r, payload)
	return h[0] & 0x0F, payload, err
}

// ReadText は ping を読み飛ばして次のテキストを返す。close なら "close:<コード>" を返す。
func (c *Client) ReadText(timeout time.Duration) (string, error) {
	for {
		op, p, err := c.Read(timeout)
		if err != nil {
			return "", err
		}
		switch op {
		case 0x1:
			return string(p), nil
		case 0x8:
			if len(p) >= 2 {
				return fmt.Sprintf("close:%d", binary.BigEndian.Uint16(p)), nil
			}
			return "close", nil
		case 0x9:
			_ = c.Send(0xA, p)
		}
	}
}

func (c *Client) Close() { _ = c.Conn.Close() }
