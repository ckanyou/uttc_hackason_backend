package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
	"github.com/ckanyou/uttc_hackason_backend/internal/usecase"
)

// 値下げ交渉の「3つの案」（このアプリの相場・ほかのサイトの相場・成功率つき）と、AI との相談。

type planOption struct {
	// 買い手: bold（強気）・balanced（バランス）・safe（確実）
	// 売り手: keep（価格を守る）・small（少しだけ譲る）・final（最終ライン）。売り手はなるべく値下げしない方向で案を出す。
	// 相場が出品価格よりはっきり高いときだけ、4つ目に raise（値上げ）を足す
	Kind        string  `json:"kind"`
	Price       int     `json:"price"`
	Probability float64 `json:"probability"` // 受け入れられる見込みの目安（0〜1）
	Message     string  `json:"message"`
}

type planResponse struct {
	Role      domain.Role      `json:"role"`
	ListPrice int              `json:"listPrice"`
	Offer     int              `json:"offer"`
	Reference int              `json:"reference"` // 相場の目安（このアプリとほかのサイトの平均）
	AppMarket domain.AppMarket `json:"appMarket"`
	Market    *ai.MarketPrice  `json:"market,omitempty"`
	Options   []planOption     `json:"options"`
	Reason    string           `json:"reason"`
	AI        bool             `json:"ai"` // false なら AI を使わずに式だけで作った案
}

var (
	buyerKinds  = []string{"bold", "balanced", "safe"}
	sellerKinds = []string{"keep", "small", "final"}
)

// negotiationInput は相談の材料を集める（当事者・出品中の商品だけ）。相場は商品ごとに覚えておく。
func (a *API) negotiationInput(ctx context.Context, r *http.Request, u domain.User) (ai.NegotiationInput, usecase.NegotiationContext, domain.AppMarket, error) {
	nc, err := a.svc.NegotiationContext(ctx, u, r.PathValue("id"))
	if err != nil {
		return ai.NegotiationInput{}, nc, domain.AppMarket{}, err
	}
	it := nc.Item
	in := ai.NegotiationInput{
		Lang: langOf(r),
		Role: string(nc.Role), Title: it.Title, Condition: conditionLabels[it.Condition], Description: it.Description,
		ListPrice: it.Price, DaysListed: int(time.Since(it.CreatedAt).Hours() / 24), Likes: it.LikeCount,
	}
	if cs, err := a.svc.Categories(ctx); err == nil {
		for _, c := range cs {
			if c.ID == it.CategoryID {
				in.Category = c.Name
			}
		}
	}
	for _, m := range nc.Messages {
		in.Messages = append(in.Messages, ai.NegotiationMessage{FromMe: m.SenderID == u.ID, Body: m.Body})
	}
	app := a.svc.AppMarket(ctx, it)
	in.App = ai.AppPrices{Count: app.Count, Sold: app.SoldCount, Low: app.Low, Median: app.Median, High: app.High}
	if a.ai != nil {
		in.Market = a.marketFor(ctx, it.ID+"|"+in.Lang, ai.DescribeInput{Lang: in.Lang, Title: it.Title, Category: in.Category, Condition: in.Condition})
	}
	return in, nc, app, nil
}

// aiNegotiationPlan は POST /api/v1/conversations/{id}/negotiation/plan。
// AI が使えない・失敗したときも、相場と式だけで3つの案を返す（ai=false）。
func (a *API) aiNegotiationPlan(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai != nil && !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	in, nc, app, err := a.negotiationInput(ctx, r, u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var draft ai.NegotiationPlanDraft
	usedAI := false
	if a.ai != nil && a.ai.Planner != nil {
		d, err := a.ai.Planner.PlanNegotiation(ctx, in)
		if err != nil {
			if !errors.Is(err, ai.ErrBlocked) && ctx.Err() == nil {
				a.log.WarnContext(ctx, "ai negotiation plan failed", "err", err.Error())
			}
		} else {
			draft, usedAI = d, len(d.Options) == 3
		}
	}
	world := 0
	if in.Market != nil {
		world = in.Market.Price
	}
	res := planResponse{Role: nc.Role, ListPrice: in.ListPrice, Offer: draft.Offer, Reference: domain.ReferencePrice(app, world, in.ListPrice),
		AppMarket: app, Market: in.Market, Reason: draft.Reason, AI: usedAI}
	if !usedAI {
		draft = fallbackPlan(in, res.Reference)
		res.Reason = draft.Reason
	}
	kinds := buyerKinds
	if nc.Role == domain.RoleSeller {
		kinds = sellerKinds
	}
	prob := func(price int) float64 {
		return domain.SuccessProbability(domain.SuccessInput{Role: nc.Role, Price: price, ListPrice: in.ListPrice,
			Reference: res.Reference, Offer: res.Offer, DaysListed: in.DaysListed, Likes: in.Likes})
	}
	for i, o := range draft.Options {
		res.Options = append(res.Options, planOption{Kind: kinds[i], Price: o.Price, Message: o.Message, Probability: prob(o.Price)})
	}
	if nc.Role == domain.RoleSeller {
		if p, ok := raisePrice(in.ListPrice, res.Reference); ok {
			res.Options = append(res.Options, planOption{Kind: "raise", Price: p, Message: raiseMessage(in.Lang, res.Reference, p), Probability: prob(p)})
		}
	}
	writeJSON(w, r, http.StatusOK, res, private)
}

// fallbackPlan は AI を使わない3つの案（相場の目安と出品価格から）。
func fallbackPlan(in ai.NegotiationInput, ref int) ai.NegotiationPlanDraft {
	list := in.ListPrice
	var ps []int
	if in.Role == string(domain.RoleBuyer) {
		target := min(ref, list*95/100)
		ps = []int{max(target*85/100, list*70/100), max(target*93/100, list*75/100), max(target, list*80/100)}
	} else {
		// 売り手はなるべく値下げしない: 価格を守る・4%引き・最終ライン（10%引きまで。相場が高ければ相場の95%）
		ps = []int{list, list * 96 / 100, min(list*97/100, max(list*90/100, ref*95/100))}
	}
	d := ai.NegotiationPlanDraft{Reason: "相場の目安と出品価格から計算した案です（AI は使っていません）"}
	if in.Lang == ai.LangEN {
		d.Reason = "Calculated from the reference price and list price (without AI)."
	}
	for _, p := range ps {
		if p != list {
			p = (p + 5) / 10 * 10 // 10円単位にしてから文を作る（文の金額と案の金額をそろえる）
		}
		msg := fmt.Sprintf("%d円でお譲りいただくことは可能でしょうか。", p)
		if in.Role == string(domain.RoleSeller) {
			msg = fmt.Sprintf("ご連絡ありがとうございます。%d円でしたらお譲りできます。", p)
			if p == list {
				msg = "ご連絡ありがとうございます。申し訳ありませんが、相場や状態を踏まえてこちらの価格でお願いしております。ご購入いただけましたらすぐに発送いたします。"
			}
		}
		if in.Lang == ai.LangEN {
			msg = fmt.Sprintf("Would %d yen work for you?", p)
		}
		d.Options = append(d.Options, ai.PlanOption{Price: p, Message: msg})
	}
	return d.Clamp(in)
}

// raisePrice は売り手の値上げの案。相場の目安が出品価格より5%以上高いときだけ、相場の目安まで（出品価格の2割増しまで）上げる。
// 値上げは相場の範囲に収める（相場より高くすると売れにくくなるだけなので）。
func raisePrice(list, ref int) (int, bool) {
	if ref*100 < list*105 {
		return 0, false
	}
	p := min(ref, list*120/100, domain.MaxPrice)
	p = p / 10 * 10 // 10円単位に切り下げ（相場の目安を超えないように）
	return p, p > list
}

func raiseMessage(lang string, ref, p int) string {
	if lang == ai.LangEN {
		return fmt.Sprintf("Thank you for your message. Similar items sell for about %d yen elsewhere, so I plan to revise the price to %d yen. The current price is available until then.", ref, p)
	}
	return fmt.Sprintf("ご連絡ありがとうございます。ほかのサイトなどの相場が%d円前後のため、価格を%d円に見直す予定です。今の価格のうちにご購入いただけましたら、すぐに発送いたします。", ref, p)
}

type chatRequest struct {
	// Text は本人の新しい質問。それまでの履歴はサーバーが持っている（画面からは送らない）
	Text string `json:"text"`
	// Plan は画面に出している案（金額と成功率だけ。AI が数字を作らずに済むよう渡す）
	Plan []struct {
		Kind        string  `json:"kind"`
		Price       int     `json:"price"`
		Probability float64 `json:"probability"`
	} `json:"plan"`
}

var kindNames = map[string]string{"bold": "強気", "balanced": "バランス", "safe": "確実", "keep": "価格を守る", "small": "少しだけ譲る", "final": "最終ライン", "raise": "値上げ"}

const (
	maxChatTurns   = 12
	maxChatTurnLen = 500
)

// aiNegotiationChat は POST /api/v1/conversations/{id}/negotiation/chat。値下げ交渉について AI と相談する。
// 質問と答えは本人の履歴として残す（相手には見えない）。AI には直近の履歴と新しい質問を渡す。
func (a *API) aiNegotiationChat(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai == nil || a.ai.Planner == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ai unavailable"}, private)
		return
	}
	var req chatRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" || utf8.RuneCountInString(req.Text) > maxChatTurnLen || len(req.Plan) > 4 {
		a.writeError(w, r, errBadRequest)
		return
	}
	if !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	in, _, _, err := a.negotiationInput(ctx, r, u)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	var plan strings.Builder
	for _, p := range req.Plan {
		limit := in.ListPrice
		if p.Kind == "raise" {
			limit = domain.MaxPrice
		}
		if kindNames[p.Kind] != "" && p.Price >= domain.MinPrice && p.Price <= limit && p.Probability >= 0 && p.Probability <= 1 {
			fmt.Fprintf(&plan, "- %s: %d円（成功率の目安 %.0f%%）\n", kindNames[p.Kind], p.Price, p.Probability*100)
		}
	}
	in.PlanSummary = plan.String()
	past, err := a.svc.NegotiationHistory(ctx, u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	history := make([]ai.ChatTurn, 0, maxChatTurns)
	for _, t := range past[max(0, len(past)-(maxChatTurns-1)):] {
		history = append(history, ai.ChatTurn{Role: t.Role, Text: t.Text})
	}
	history = append(history, ai.ChatTurn{Role: "user", Text: req.Text})
	start := time.Now()
	reply, err := a.ai.Planner.NegotiationChat(ctx, in, history)
	a.log.InfoContext(ctx, "ai negotiation chat", "ms", time.Since(start).Milliseconds(), "turns", len(history), "ok", err == nil)
	if err != nil {
		if errors.Is(err, ai.ErrBlocked) {
			writeJSON(w, r, http.StatusUnprocessableEntity, errorBody{Error: "blocked"}, private)
			return
		}
		writeJSON(w, r, http.StatusBadGateway, errorBody{Error: "failed"}, private)
		return
	}
	turns, err := a.svc.SaveNegotiationTurns(context.WithoutCancel(ctx), u, r.PathValue("id"), req.Text, reply)
	if err != nil {
		a.log.WarnContext(ctx, "save negotiation chat failed", "err", err.Error())
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"reply": reply, "turns": turns}, private)
}

// negotiationHistory は GET /api/v1/conversations/{id}/negotiation/chat（本人の相談の履歴）。
func (a *API) negotiationHistory(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	turns, err := a.svc.NegotiationHistory(r.Context(), u, r.PathValue("id"))
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"turns": turns}, private)
}

// clearNegotiationHistory は DELETE /api/v1/conversations/{id}/negotiation/chat（本人の相談の履歴を消す）。
func (a *API) clearNegotiationHistory(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if err := a.svc.ClearNegotiationHistory(r.Context(), u, r.PathValue("id")); err != nil {
		a.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
