// Package ws は WebSocket（RFC 6455）のサーバー側を、このアプリに要る分だけ実装する。
//
// 使い方を絞っている: サーバーから送るのはテキストと ping・close だけ、ブラウザから受けるのは
// 小さいテキスト（最初の認証の1通）と pong・close だけ。分割されたフレームや拡張（圧縮）は受け付けない。
// こうして実装を小さく保ち、受け取る長さに上限を設けて、巨大なフレームでメモリを使わせない。
package ws

import (
	"bufio"
	"crypto/sha1" //nolint:gosec // RFC 6455 のハンドシェイクで決められた計算（安全性には使わない）
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// RFC 6455 で決められた値。
const (
	acceptGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

	opContinuation = 0x0
	OpText         = 0x1
	opBinary       = 0x2
	OpClose        = 0x8
	OpPing         = 0x9
	OpPong         = 0xA
)

// 閉じるときの理由コード。4000 番台はアプリが自由に使える。
const (
	CloseNormal       = 1000
	CloseGoingAway    = 1001
	CloseProtocol     = 1002
	CloseUnsupported  = 1003
	CloseTooBig       = 1009
	CloseUnauthorized = 4401
	CloseNotFound     = 4404
)

var (
	ErrNotWebSocket = errors.New("ws: not a websocket handshake")
	ErrBadOrigin    = errors.New("ws: origin not allowed")
	ErrTooBig       = errors.New("ws: message too big")
	ErrProtocol     = errors.New("ws: protocol error")
)

// Conn は1本の WebSocket 接続。書き込みは複数の goroutine から呼んでよい（中で順番にする）。
type Conn struct {
	conn net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex
	// readTimeout があれば、フレームを1つ読むたびに読み込みの期限をその分だけ延ばす
	// （ping への pong が届き続ける限り切れず、相手が黙って消えたら切れる）
	readTimeout time.Duration
}

// SetReadTimeout はフレームごとの読み込みの期限（0 なら無し）。
func (c *Conn) SetReadTimeout(d time.Duration) {
	c.readTimeout = d
	if d > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(d))
	}
}

// Accept は Sec-WebSocket-Key から Sec-WebSocket-Accept を計算する。
func Accept(key string) string {
	h := sha1.Sum([]byte(key + acceptGUID)) //nolint:gosec // 同上
	return base64.StdEncoding.EncodeToString(h[:])
}

// hasToken は「Connection: keep-alive, Upgrade」のようなカンマ区切りの値に token が含まれるか（大文字小文字は区別しない）。
func hasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// Upgrade はハンドシェイクを確かめて接続を乗っ取り、101 を返す。
// originOK が false を返す Origin は断る（ほかのサイトのページから利用者の名前でつながれるのを防ぐ）。
// 失敗したときは、まだ乗っ取っていなければ HTTP のエラーを返し終えている。
func Upgrade(w http.ResponseWriter, r *http.Request, originOK func(string) bool) (*Conn, error) {
	key := r.Header.Get("Sec-WebSocket-Key")
	if r.Method != http.MethodGet || !hasToken(r.Header, "Connection", "upgrade") || !hasToken(r.Header, "Upgrade", "websocket") ||
		r.Header.Get("Sec-WebSocket-Version") != "13" {
		http.Error(w, "websocket only", http.StatusBadRequest)
		return nil, ErrNotWebSocket
	}
	if k, err := base64.StdEncoding.DecodeString(key); err != nil || len(k) != 16 {
		http.Error(w, "bad key", http.StatusBadRequest)
		return nil, ErrNotWebSocket
	}
	if !originOK(r.Header.Get("Origin")) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return nil, ErrBadOrigin
	}
	nc, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "upgrade failed", http.StatusInternalServerError)
		return nil, fmt.Errorf("ws: hijack: %w", err)
	}
	_ = nc.SetDeadline(time.Time{}) // サーバー全体の読み書きの期限を外す（このあとは自分で決める）
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + Accept(key) + "\r\n\r\n"
	if _, err := nc.Write([]byte(resp)); err != nil {
		_ = nc.Close()
		return nil, err
	}
	return &Conn{conn: nc, r: brw.Reader}, nil
}

// SetReadDeadline は次の読み込みの期限（0 なら無し）。
func (c *Conn) SetReadDeadline(t time.Time) error { return c.conn.SetReadDeadline(t) }

// Close は接続を切る（close フレームは送らない。送るなら先に WriteClose）。
func (c *Conn) Close() error { return c.conn.Close() }

// writeFrame はサーバーからの1フレーム（マスクなし・分割なし）を書く。10秒で書けなければ失敗にする。
func (c *Conn) writeFrame(op byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|op) // FIN
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n)) //nolint:gosec // n < 126（直前の分岐）
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n)) //nolint:gosec // n <= 0xFFFF（直前の分岐）
	default:
		hdr = append(hdr, 127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.conn.Write(append(hdr, payload...)); err != nil {
		return err
	}
	return nil
}

func (c *Conn) WriteText(b []byte) error { return c.writeFrame(OpText, b) }
func (c *Conn) WritePing() error         { return c.writeFrame(OpPing, nil) }

// WriteClose は理由コードつきの close を送る。
func (c *Conn) WriteClose(code int, reason string) error {
	if len(reason) > 120 {
		reason = reason[:120]
	}
	b := binary.BigEndian.AppendUint16(nil, uint16(code)) //nolint:gosec // コードは 1000〜4999 の定数だけ
	return c.writeFrame(OpClose, append(b, reason...))
}

// ReadText は次のテキストメッセージを返す。ping には pong で答え、pong は読み飛ばす。
// 相手が close を送ってきたら close を返して io.EOF。limit を超える長さ・マスクなし・分割・バイナリは
// プロトコル違反として close を送り、エラーを返す。
func (c *Conn) ReadText(limit int) ([]byte, error) {
	for {
		op, payload, err := c.readFrame(limit)
		if err != nil {
			code := CloseProtocol
			if errors.Is(err, ErrTooBig) {
				code = CloseTooBig
			}
			if !errors.Is(err, io.EOF) && !isNetErr(err) {
				_ = c.WriteClose(code, "")
			}
			return nil, err
		}
		switch op {
		case OpText:
			return payload, nil
		case OpPing:
			if err := c.writeFrame(OpPong, payload); err != nil {
				return nil, err
			}
		case OpPong:
		case OpClose:
			_ = c.WriteClose(CloseNormal, "")
			return nil, io.EOF
		default:
			_ = c.WriteClose(CloseUnsupported, "")
			return nil, ErrProtocol
		}
	}
}

func isNetErr(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) || errors.Is(err, net.ErrClosed)
}

func (c *Conn) readFrame(limit int) (byte, []byte, error) {
	if c.readTimeout > 0 {
		_ = c.conn.SetReadDeadline(time.Now().Add(c.readTimeout))
	}
	var h [2]byte
	if _, err := io.ReadFull(c.r, h[:]); err != nil {
		return 0, nil, err
	}
	fin, rsv, op := h[0]&0x80 != 0, h[0]&0x70, h[0]&0x0F
	masked, n := h[1]&0x80 != 0, uint64(h[1]&0x7F)
	if rsv != 0 || !masked || !fin || op == opContinuation || op == opBinary {
		return 0, nil, ErrProtocol // 拡張・マスクなし（ブラウザは必ずマスクする）・分割・バイナリは受けない
	}
	switch n {
	case 126:
		var b [2]byte
		if _, err := io.ReadFull(c.r, b[:]); err != nil {
			return 0, nil, err
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err := io.ReadFull(c.r, b[:]); err != nil {
			return 0, nil, err
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	if op >= OpClose && n > 125 {
		return 0, nil, ErrProtocol // 制御フレームは 125 バイトまで
	}
	if n > uint64(limit) { //nolint:gosec // limit は正の定数
		return 0, nil, ErrTooBig // 読む前に断る（長さの申告だけで大きなメモリを取らない）
	}
	var mask [4]byte
	if _, err := io.ReadFull(c.r, mask[:]); err != nil {
		return 0, nil, err
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(c.r, payload); err != nil {
		return 0, nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return op, payload, nil
}
