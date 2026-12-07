package usecase

import (
	"context"
)

// Translations は覚えている翻訳（元の文のハッシュ → 訳）。
func (s *Service) Translations(ctx context.Context, lang string, hashes []string) (map[string]string, error) {
	return s.store.Translations(ctx, lang, hashes)
}

// SaveTranslations は翻訳を覚える。
func (s *Service) SaveTranslations(ctx context.Context, lang string, byHash map[string]string) error {
	return s.store.SaveTranslations(ctx, lang, byHash, s.now().UTC())
}
