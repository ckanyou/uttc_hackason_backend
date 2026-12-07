package server_test

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/auth"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/httpapi"
	"github.com/ckanyou/uttc_hackason_backend/internal/server"
	"github.com/ckanyou/uttc_hackason_backend/internal/store/memory"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// fixedPlanner は決まった3案を返し、相談では受け取った材料を覚える。
type fixedPlanner struct {
	last    ai.NegotiationInput
	history []ai.ChatTurn
}

func (p *fixedPlanner) PlanNegotiation(_ context.Context, in ai.NegotiationInput) (ai.NegotiationPlanDraft, error) {
	p.last = in
	return ai.NegotiationPlanDraft{Offer: 800, Reason: "相場から", Options: []ai.PlanOption{
		{Price: 750, Message: "750円でいかがでしょうか"}, {Price: 850, Message: "850円では"}, {Price: 920, Message: "920円では"}}}.Clamp(in), nil
}

func (p *fixedPlanner) NegotiationChat(_ context.Context, in ai.NegotiationInput, h []ai.ChatTurn) (string, error) {
	p.last, p.history = in, h
	return "850円がおすすめです", nil
}

func newPlanServer(t *testing.T, planner ai.NegotiationPlanner) (*httptest.Server, string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st := memory.New([]domain.Category{{ID: catID, Name: "本・雑誌・漫画"}})
	isOwn := func(s string) bool { return strings.HasPrefix(s, "https://img.test/") }
	deps := &httpapi.AIDeps{Market: &countingMarket{}}
	if planner != nil {
		deps.Planner = planner
	}
	srv := httptest.NewServer(server.Handler(ctx, server.Options{
		Service: usecase.NewService(st, isOwn), Verifier: auth.DevVerifier{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), AllowedOrigins: []string{origin}, AI: deps,
	}))
	t.Cleanup(srv.Close)
	register(t, srv, "dev:seller")
	register(t, srv, "dev:buyer")
	// このアプリの似た商品（売れたもの含む）
	for _, p := range []int{700, 900, 1100} {
		do(t, srv, "POST", "/api/v1/items", "dev:seller", map[string]any{"categoryId": catID, "title": "微積分の教科書 第2版", "price": p,
			"condition": "good", "images": []string{"https://img.test/a.webp"}}, nil)
	}
	itemID := createItem(t, srv, "dev:seller") // 「微積分の教科書」1000円
	_, b := do(t, srv, "POST", "/api/v1/conversations", "dev:buyer", map[string]string{"itemId": itemID}, nil)
	var conv struct{ ID string }
	_ = json.Unmarshal(b, &conv)
	return srv, "/api/v1/conversations/" + conv.ID + "/negotiation"
}

type planBody struct {
	Offer, Reference int
	AppMarket        domain.AppMarket
	Market           *ai.MarketPrice
	Options          []struct {
		Kind        string
		Price       int
		Probability float64
		Message     string
	}
	AI bool
}

func TestNegotiationPlan(t *testing.T) {
	p := &fixedPlanner{}
	srv, base := newPlanServer(t, p)
	resp, b := do(t, srv, "POST", base+"/plan", "dev:buyer", nil, nil)
	var got planBody
	_ = json.Unmarshal(b, &got)
	if resp.StatusCode != 200 || !got.AI || len(got.Options) != 3 || got.Market == nil || got.AppMarket.Count != 3 || got.AppMarket.Median != 900 {
		t.Fatalf("plan: %d %s", resp.StatusCode, b)
	}
	if got.Reference != (900+800)/2 || got.Options[0].Kind != "bold" || got.Options[2].Kind != "safe" {
		t.Fatalf("目安と並び: %s", b)
	}
	if !(got.Options[0].Probability < got.Options[1].Probability && got.Options[1].Probability < got.Options[2].Probability) {
		t.Fatalf("買い手は高く頼むほど成功率が高い: %s", b)
	}
	if p.last.App.Median != 900 || p.last.Market == nil {
		t.Fatalf("AI に両方の相場を渡す: %+v", p.last)
	}
	// 相談: 画面の案（金額と成功率）を渡し、履歴はサーバーが持つ
	ask := func(text string) (int, string) {
		resp, b := do(t, srv, "POST", base+"/chat", "dev:buyer", map[string]any{
			"text": text, "plan": []map[string]any{{"kind": "balanced", "price": 850, "probability": 0.6}},
		}, nil)
		return resp.StatusCode, string(b)
	}
	if code, b := ask("いくらで頼めばいい？"); code != 200 || !strings.Contains(b, "850円がおすすめです") || !strings.Contains(p.last.PlanSummary, "850円（成功率の目安 60%）") {
		t.Fatalf("chat: %d %s %q", code, b, p.last.PlanSummary)
	}
	if code, _ := ask("理由は？"); code != 200 || len(p.history) != 3 || p.history[0].Text != "いくらで頼めばいい？" || p.history[1].Role != "ai" {
		t.Fatalf("2回目は前の質問と答えも AI に渡す: %+v", p.history)
	}
	// 履歴は本人だけ・相手には見えない
	_, b = do(t, srv, "GET", base+"/chat", "dev:buyer", nil, nil)
	if strings.Count(string(b), `"role":"ai"`) != 2 || !strings.Contains(string(b), "理由は？") {
		t.Fatalf("history: %s", b)
	}
	_, b = do(t, srv, "GET", base+"/chat", "dev:seller", nil, nil)
	if !strings.Contains(string(b), `"turns":[]`) {
		t.Fatalf("相手には見えない: %s", b)
	}
	if resp, _ := do(t, srv, "GET", base+"/chat", "dev:other", nil, nil); resp.StatusCode == 200 {
		t.Fatal("当事者以外は見られない")
	}
	if resp, _ := do(t, srv, "DELETE", base+"/chat", "dev:buyer", nil, nil); resp.StatusCode != 204 {
		t.Fatal("消せる")
	}
	_, b = do(t, srv, "GET", base+"/chat", "dev:buyer", nil, nil)
	if !strings.Contains(string(b), `"turns":[]`) {
		t.Fatalf("消えた: %s", b)
	}
	if code, _ := ask(""); code != 400 {
		t.Fatalf("空の質問: %d", code)
	}
}

func TestNegotiationPlanWithoutAI(t *testing.T) {
	srv, base := newPlanServer(t, nil)
	resp, b := do(t, srv, "POST", base+"/plan", "dev:seller", nil, nil)
	var got planBody
	_ = json.Unmarshal(b, &got)
	if resp.StatusCode != 200 || got.AI || len(got.Options) != 3 || got.Options[0].Price <= got.Options[2].Price {
		t.Fatalf("AI なしでも式で3案（売り手は高い順）: %d %s", resp.StatusCode, b)
	}
	if got.Options[0].Kind != "keep" || got.Options[0].Price != 1000 || got.Options[2].Kind != "final" || got.Options[2].Price < 900 {
		t.Fatalf("売り手は値下げしない案から・最終ラインも1割引きまで: %s", b)
	}
	if resp, _ := do(t, srv, "POST", base+"/chat", "dev:seller", map[string]any{"text": "x"}, nil); resp.StatusCode != 503 {
		t.Fatalf("相談は AI が要る: %d", resp.StatusCode)
	}
}

// 案の金額と、送る文の中の金額がそろっている（丸めで食い違わない）。
func TestNegotiationPlanMessageMatchesPrice(t *testing.T) {
	srv, base := newPlanServer(t, nil)
	for _, who := range []string{"dev:buyer", "dev:seller"} {
		_, b := do(t, srv, "POST", base+"/plan", who, nil, nil)
		var got planBody
		_ = json.Unmarshal(b, &got)
		for _, o := range got.Options {
			if o.Price%10 != 0 && o.Price != 1000 {
				t.Errorf("10円単位: %d", o.Price)
			}
			if o.Price != 1000 && !strings.Contains(o.Message, strconv.Itoa(o.Price)+"円") {
				t.Errorf("%s: 文の金額が案と違う: %d %q", who, o.Price, o.Message)
			}
		}
	}
}
