package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
)

// aiNegotiation は DM の値下げ交渉の相談。当事者が押したときだけ、その人の立場で次の一手を提案する。
// 相場は商品ごとに30分覚えておく（同じ会話で何度押しても検索は1回）。相場が取れなくても提案は返す。
func (a *API) aiNegotiation(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai == nil || a.ai.Negotiator == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ai unavailable"}, private)
		return
	}
	if !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	start := time.Now()
	in, _, _, err := a.negotiationInput(ctx, r, u) // このアプリの相場とほかのサイトの相場の両方を材料にする
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	adv, err := a.ai.Negotiator.AdviseNegotiation(ctx, in)
	a.log.InfoContext(ctx, "ai negotiation", "role", in.Role, "ms", time.Since(start).Milliseconds(), "market", in.Market != nil, "ok", err == nil)
	if err != nil {
		if errors.Is(err, ai.ErrBlocked) {
			writeJSON(w, r, http.StatusUnprocessableEntity, errorBody{Error: "blocked"}, private)
			return
		}
		a.log.ErrorContext(ctx, "ai negotiation failed", "err", err.Error())
		writeJSON(w, r, http.StatusBadGateway, errorBody{Error: "failed"}, private)
		return
	}
	writeJSON(w, r, http.StatusOK, adv, private)
}

// marketFor は商品の相場を覚えている分から返し、無ければ調べて覚える。調べられなければ nil（相場なしで提案する）。
func (a *API) marketFor(ctx context.Context, key string, in ai.DescribeInput) *ai.MarketPrice {
	if a.ai.Market == nil {
		return nil
	}
	if m, ok := a.ai.MarketCache.Get(key); ok {
		return &m
	}
	m, err := a.ai.Market.MarketPrice(ctx, in)
	if err != nil || m.Price == 0 {
		if err != nil && ctx.Err() == nil {
			a.log.WarnContext(ctx, "negotiation market failed", "err", err.Error())
		}
		return nil
	}
	a.ai.MarketCache.Set(key, m)
	return &m
}
