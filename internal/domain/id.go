package domain

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

// crockford は ULID と同じ Crockford Base32 の文字集合。
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// NewID は ULID 形式（26文字）の ID を返す。
// 先頭48bitがミリ秒時刻なので作成順に並び、残り80bitは暗号論的乱数なので推測されにくい。
func NewID() string { return newIDAt(time.Now()) }

func newIDAt(t time.Time) string {
	var b [16]byte
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(t.UnixMilli()))
	copy(b[0:6], ts[2:8]) // 下位48bit = ミリ秒時刻
	if _, err := rand.Read(b[6:]); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return encodeULID(b)
}

func encodeULID(b [16]byte) string {
	// 128bit を 5bit ずつ、先頭に2bitの0を補って26文字にする。
	hi := binary.BigEndian.Uint64(b[0:8])
	lo := binary.BigEndian.Uint64(b[8:16])
	var out [26]byte
	for i := 25; i >= 0; i-- {
		out[i] = crockford[lo&0x1f]
		lo = lo>>5 | hi<<59
		hi >>= 5
	}
	return string(out[:])
}

// IsValidID は ID の形式チェック（URL パラメータの検証用）。
func IsValidID(s string) bool {
	if len(s) != 26 || s[0] > '7' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isDigit := c >= '0' && c <= '9'
		isUpper := c >= 'A' && c <= 'Z'
		if !isDigit && !isUpper || c == 'I' || c == 'L' || c == 'O' || c == 'U' {
			return false
		}
	}
	return true
}
