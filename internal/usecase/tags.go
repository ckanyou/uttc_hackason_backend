package usecase

import (
	"context"
	"log/slog"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// AliasFunc は、タグの言い換え（読み・英語の綴り・よくある略し方）を AI に尋ねる。ラベル → 別名。
type AliasFunc func(ctx context.Context, labels []string) (map[string][]string, error)

// aliasTimeout は出品・編集のときに AI の言い換えを待つ上限。超えたら組み込みの辞書だけで保存する
// （出品の速さを優先する。次に同じタグが出品されたときにまた尋ねる）。
const aliasTimeout = 3 * time.Second

// SetTagAliasAI は言い換えを尋ねる AI を登録する（nil なら組み込みの辞書と、覚えてある言い換えだけ）。
func (s *Service) SetTagAliasAI(f AliasFunc) { s.aliasAI = f }

// tagRows はタグに検索用の鍵（正規化形と別名）を付ける。
// 別名は 組み込みの辞書 → 覚えてある言い換え（DB）→ AI（まだ知らないタグだけ・まとめて1回）の順に探す。
func (s *Service) tagRows(ctx context.Context, labels []string) []domain.ItemTag {
	if len(labels) == 0 {
		return []domain.ItemTag{}
	}
	norms := make([]string, len(labels))
	for i, l := range labels {
		norms[i] = domain.NormalizeTag(l)
	}
	known, err := s.store.TagAliases(ctx, norms)
	if err != nil {
		known = map[string][]string{}
	}
	var unknown []string
	for i, l := range labels {
		if _, ok := known[norms[i]]; !ok && domain.BuiltinAliases(l) == nil {
			unknown = append(unknown, l)
		}
	}
	if len(unknown) > 0 && s.aliasAI != nil {
		actx, cancel := context.WithTimeout(ctx, aliasTimeout)
		got, err := s.aliasAI(actx, unknown)
		cancel()
		if err != nil {
			slog.WarnContext(ctx, "tag aliases failed", "err", err.Error(), "n", len(unknown))
		} else {
			learned := map[string][]string{}
			for l, as := range got {
				n := domain.NormalizeTag(l)
				as = cleanAliases(l, as)
				known[n] = as
				learned[n] = as // 別名が無い（言い換えようがない）ことも覚えて、次から尋ねない
			}
			if len(learned) > 0 {
				if err := s.store.SaveTagAliases(ctx, learned, s.now()); err != nil {
					slog.WarnContext(ctx, "save tag aliases failed", "err", err.Error())
				}
			}
		}
	}
	out := make([]domain.ItemTag, len(labels))
	for i, l := range labels {
		out[i] = domain.ItemTag{Label: l, Norm: norms[i], Keys: domain.TagKeys(l, domain.BuiltinAliases(l), known[norms[i]])}
	}
	return out
}

// cleanAliases は AI の言い換えを整える（長すぎ・空・元と同じ形のものを除き、最大 MaxTagAliases 個）。
func cleanAliases(label string, as []string) []string {
	self := domain.NormalizeTag(label)
	seen := map[string]bool{self: true}
	out := []string{}
	for _, a := range as {
		a = domain.CleanTagLabel(a)
		n := domain.NormalizeTag(a)
		if a == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, a)
		if len(out) == domain.MaxTagAliases {
			break
		}
	}
	return out
}

// RememberTagAliases は AI が出したタグ候補の言い換えを覚える（タグの提案のときに一緒に得られるので、
// 出品のときに改めて AI を呼ばずに済む）。
func (s *Service) RememberTagAliases(ctx context.Context, sugs []domain.TagSuggestion) {
	m := map[string][]string{}
	for _, t := range sugs {
		if n := domain.NormalizeTag(t.Label); n != "" {
			m[n] = cleanAliases(t.Label, t.Aliases)
		}
	}
	if len(m) == 0 {
		return
	}
	if err := s.store.SaveTagAliases(ctx, m, s.now()); err != nil {
		slog.WarnContext(ctx, "save tag aliases failed", "err", err.Error())
	}
}

// PopularTags はタグの入力補完と「人気のタグ」。q が空なら人気順、あれば q で始まるもの（表記ゆれは吸収）。
func (s *Service) PopularTags(ctx context.Context, q string) ([]domain.TagCount, error) {
	n := domain.NormalizeTag(q)
	if q != "" && n == "" {
		return []domain.TagCount{}, nil
	}
	return s.store.PopularTags(ctx, n, 20)
}
