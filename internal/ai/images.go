package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// MaxImageBytes は Storage のルールの上限と同じ。
const MaxImageBytes = 5 << 20

var errBadImage = errors.New("bad image")

// ImageFetcher は商品画像を取ってくる。サーバーから任意の URL に通信させる攻撃（SSRF）を防ぐため、
// 自分たちの Storage の URL（IsOwn が true）だけを取りに行き、リダイレクトにも従わない。
type ImageFetcher struct {
	HTTP  *http.Client
	IsOwn func(string) bool
}

// NewImageFetcher はリダイレクトを拒否するクライアントを作る。
func NewImageFetcher(base *http.Client, isOwn func(string) bool) *ImageFetcher {
	c := *base
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &ImageFetcher{HTTP: &c, IsOwn: isOwn}
}

// FetchAll は並行して取得する（4枚を順番に取るより速い）。1枚でも不正なら全体を失敗にする。
func (f *ImageFetcher) FetchAll(ctx context.Context, urls []string) ([]Image, error) {
	out := make([]Image, len(urls))
	errs := make([]error, len(urls))
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var wg sync.WaitGroup
	for i, u := range urls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i], errs[i] = f.fetch(ctx, u)
			if errs[i] != nil {
				cancel() // 1枚失敗したら残りの通信も止める
			}
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

func (f *ImageFetcher) fetch(ctx context.Context, u string) (Image, error) {
	if !strings.HasPrefix(u, "https://") || !f.IsOwn(u) {
		return Image{}, fmt.Errorf("%w: not our storage", errBadImage)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Image{}, err
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return Image{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Image{}, fmt.Errorf("%w: status %d", errBadImage, resp.StatusCode)
	}
	mt := strings.TrimSpace(strings.SplitN(resp.Header.Get("Content-Type"), ";", 2)[0])
	if mt != "image/webp" && mt != "image/jpeg" && mt != "image/png" {
		return Image{}, fmt.Errorf("%w: content-type %q", errBadImage, mt)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxImageBytes+1))
	if err != nil {
		return Image{}, err
	}
	if len(data) > MaxImageBytes {
		return Image{}, fmt.Errorf("%w: too large", errBadImage)
	}
	return Image{MIMEType: mt, Data: data}, nil
}

// IsBadImage は入力側の問題（400 で返すべき）かどうか。
func IsBadImage(err error) bool { return errors.Is(err, errBadImage) }
