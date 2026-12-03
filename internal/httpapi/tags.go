package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ckanyou/uttc_hackason_backend/internal/ai"
	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// listTags はタグの入力補完と人気のタグ。q（表記ゆれは吸収）で始まるものを、使われている数の多い順に。
func (a *API) listTags(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if utf8.RuneCountInString(q) > domain.MaxTagRunes {
		a.writeError(w, r, errBadRequest)
		return
	}
	tags, err := a.svc.PopularTags(r.Context(), q)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"tags": tags}, noCache)
}

type tagsRequest struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	CategoryID  string   `json:"categoryId"`
	Images      []string `json:"images"`
	// Tags は出品者がすでに付けたタグ（同じものは提案しない）
	Tags []string `json:"tags"`
}

// aiTags は AI がタグを提案する。提案の言い換え（読み・英語の綴り）は覚えておき、出品のときの検索用の鍵に使う。
func (a *API) aiTags(w http.ResponseWriter, r *http.Request) {
	u, err := a.currentUser(r)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if a.ai == nil || a.ai.Tagger == nil {
		writeJSON(w, r, http.StatusServiceUnavailable, errorBody{Error: "ai unavailable"}, private)
		return
	}
	var req tagsRequest
	if err := decodeJSON(r, &req); err != nil {
		a.writeError(w, r, err)
		return
	}
	req.Title, req.Description = strings.TrimSpace(req.Title), strings.TrimSpace(req.Description)
	if (req.Title == "" && len(req.Images) == 0) || utf8.RuneCountInString(req.Title) > domain.MaxTitleLen ||
		utf8.RuneCountInString(req.Description) > domain.MaxDescLen || len(req.Images) > ai.MaxImages {
		a.writeError(w, r, errBadRequest)
		return
	}
	have, err := domain.ValidateTags(req.Tags)
	if err != nil {
		a.writeError(w, r, err)
		return
	}
	if !a.ai.Limits.Allow(u.ID) {
		w.Header().Set("Retry-After", "10")
		writeJSON(w, r, http.StatusTooManyRequests, errorBody{Error: "rate limited"}, private)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	in := ai.TagsInput{DescribeInput: ai.DescribeInput{Lang: langOf(r), Title: req.Title}, Description: req.Description,
		Labels: have, Suggest: domain.MaxSuggestTags}
	if cs, err := a.svc.Categories(ctx); err == nil {
		for _, c := range cs {
			if c.ID == req.CategoryID {
				in.Category = c.Name
			}
		}
	}
	if urls := req.Images[:min(len(req.Images), 2)]; len(urls) > 0 && a.ai.Images != nil {
		if imgs, err := a.ai.Images.FetchAll(ctx, urls); err == nil {
			in.Images = imgs
		} else if ai.IsBadImage(err) {
			a.writeError(w, r, errBadRequest)
			return
		}
	}
	got, err := a.ai.Tagger.Tags(ctx, in)
	if err != nil {
		a.log.WarnContext(ctx, "ai tags failed", "err", err.Error())
		writeJSON(w, r, http.StatusBadGateway, errorBody{Error: "ai failed"}, private)
		return
	}
	sugs := make([]domain.TagSuggestion, 0, len(got))
	for _, t := range got {
		sugs = append(sugs, domain.TagSuggestion{Label: t.Label, Aliases: t.Aliases})
	}
	// 覚えるのは検索用の言い換え。保存に失敗しても提案は返す
	a.svc.RememberTagAliases(context.WithoutCancel(ctx), sugs)
	writeJSON(w, r, http.StatusOK, map[string]any{"tags": newTagLabels(have, got)}, private)
}

// newTagLabels は提案から、整えたうえで出品者のタグと重ならない新しいものだけを返す。
func newTagLabels(have []string, got []ai.TagSuggestion) []string {
	seen := map[string]bool{}
	for _, h := range have {
		seen[domain.NormalizeTag(h)] = true
	}
	out := []string{}
	for _, t := range got {
		l := domain.CleanTagLabel(t.Label)
		n := domain.NormalizeTag(l)
		if l == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, l)
		if len(out) == domain.MaxSuggestTags {
			break
		}
	}
	return out
}

// AliasFunc は AI の Tagger を、usecase が使う「言い換えを尋ねる」関数にする。
func AliasFunc(t ai.Tagger) func(ctx context.Context, labels []string) (map[string][]string, error) {
	return func(ctx context.Context, labels []string) (map[string][]string, error) {
		got, err := t.Tags(ctx, ai.TagsInput{Labels: labels})
		if err != nil {
			return nil, err
		}
		out := map[string][]string{}
		want := map[string]string{}
		for _, l := range labels {
			want[domain.NormalizeTag(l)] = l
		}
		for _, g := range got {
			if l, ok := want[domain.NormalizeTag(g.Label)]; ok { // 尋ねたタグの答えだけ使う
				out[l] = g.Aliases
			}
		}
		return out, nil
	}
}
