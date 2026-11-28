package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// countingMarket は相場を調べた回数を数える（同じ商品は覚えた分を使うか確かめる）。
type countingMarket struct{ n atomic.Int32 }

func (c *countingMarket) MarketPrice(context.Context, ai.DescribeInput) (ai.MarketPrice, error) {
	c.n.Add(1)
	return ai.MarketPrice{Low: 600, High: 900, Price: 800, Sources: []ai.MarketSource{}}, nil
}

// recordingNegotiator は渡された材料を覚え、買い手には 850 円を提案する。
type recordingNegotiator struct{ last ai.NegotiationInput }

func (r *recordingNegotiator) AdviseNegotiation(_ context.Context, in ai.NegotiationInput) (ai.NegotiationAdvice, error) {
	r.last = in
	return ai.NegotiationAdvice{Action: ai.ActPropose, Price: 850, Message: "850円でいかがでしょうか", Reason: "相場は600〜900円"}.Sanitize(in), nil
}

func TestNegotiationAdvice(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "本・雑誌・漫画"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	mk, neg := &countingMarket{}, &recordingNegotiator{}
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowedOrigins: []string{origin},
		AI: &httpapi.AIDeps{Market: mk, Negotiator: neg},
	}))
	t.Cleanup(srv.Close)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	register(t, srv, "dev:other")
	itemID := createItem(t, srv, "dev:seller") // 1000円
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var conv struct{ ID string }
	_ = json.Unmarshal(b, &conv)
	do(t, srv, "POST", "/api/v1/conversations/"+conv.ID+"/messages", "dev:buyer", map[string]string{"body": "800円になりませんか？"}, nil)

	url := "/api/v1/conversations/" + conv.ID + "/negotiation"
	resp, b := do(t, srv, "POST", url, "dev:buyer", nil, nil)
	if resp.StatusCode != 200 || !strings.Contains(string(b), `"action":"propose"`) || !strings.Contains(string(b), `"price":850`) || !strings.Contains(string(b), `"low":600`) {
		t.Fatalf("buyer: %d %s", resp.StatusCode, b)
	}
	if neg.last.Role != "buyer" || neg.last.ListPrice != 1000 || neg.last.Market == nil || len(neg.last.Messages) != 1 || !neg.last.Messages[0].FromMe {
		t.Fatalf("input: %+v", neg.last)
	}
	// 売り手の立場では、買い手向けの手（propose）は出さない
	if _, b := do(t, srv, "POST", url, "dev:seller", nil, nil); !strings.Contains(string(b), `"action":"wait"`) || neg.last.Messages[0].FromMe {
		t.Fatalf("seller: %s", b)
	}
	if mk.n.Load() != 1 {
		t.Fatalf("market must be cached per item: %d", mk.n.Load())
	}
	// 当事者以外には存在も見せない
	if resp, _ := do(t, srv, "POST", url, "dev:other", nil, nil); resp.StatusCode != 404 {
		t.Fatalf("other: %d", resp.StatusCode)
	}
	// 売れた後は交渉しない
	do(t, srv, "POST", "/api/v1/items/"+itemID+"/purchase", "dev:buyer", pinBody, nil)
	if resp, _ := do(t, srv, "POST", url, "dev:buyer", nil, nil); resp.StatusCode != 409 {
		t.Fatalf("after purchase: %d", resp.StatusCode)
	}
}
