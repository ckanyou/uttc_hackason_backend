package memory

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/ckanyou/uttc_hackason_backend/internal/domain"
)

// 画像0枚の商品でも images は null でなく [] になる（実際にフロントが落ちたバグの再発防止）。
func TestGetItemImagesNeverNull(t *testing.T) {
	ctx := context.Background()
	s := New(nil)
	u := domain.User{ID: domain.NewID(), FirebaseUID: "f"}
	_ = s.CreateUser(ctx, u)
	for _, imgs := range [][]string{nil, {}} {
		it := domain.Item{ID: domain.NewID(), SellerID: u.ID, Status: domain.ItemOnSale, Images: imgs, CreatedAt: time.Now()}
		if err := s.CreateItem(ctx, it); err != nil {
			t.Fatal(err)
		}
		got, _ := s.GetItem(ctx, it.ID)
		b, _ := json.Marshal(got)
		if !strings.Contains(string(b), `"images":[]`) {
			t.Fatalf("images must be []: %s", b)
		}
	}
}
