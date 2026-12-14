package player

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAddCoinsKeepsPurchasesMadeWhileSeated(t *testing.T) {
	s := NewStore("")
	p := s.GetOrCreate(30001, "seated", 0)
	start := p.Coins
	if _, err := s.BuyShopItem(30001, "shop_ice", 1); err != nil { // store-side spend while the seat holds `start`
		t.Fatal(err)
	}
	s.AddCoins(30001, 700) // table result settled as a delta
	if got := s.GetOrCreate(30001, "", 0).Coins; got != start-1200+700 {
		t.Fatalf("wallet = %d, want %d (purchase must not be refunded by the table settle)", got, start-1200+700)
	}
}

func TestCorruptSaveRefusesToStart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.json")
	if err := os.WriteFile(path, []byte(`{"1": {"coins": 5`), 0o644); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if recover() == nil {
			t.Fatal("NewStore must refuse a corrupt save instead of starting empty")
		}
		if raw, _ := os.ReadFile(path); string(raw) != `{"1": {"coins": 5` {
			t.Fatal("corrupt save must be left untouched for recovery")
		}
	}()
	NewStore(path)
}

func TestShopKeyNoLongerPrintsJade(t *testing.T) {
	if err := ValidateEthicalMonetizationInvariants(); err != nil {
		t.Fatal(err)
	}
	for _, it := range ShopCatalog {
		if it.Currency == "jade" {
			t.Fatalf("%s is still jade-priced", it.ID)
		}
	}
}

func TestReceiptCanOnlyBeRedeemedOnce(t *testing.T) {
	s := NewStore("")
	s.GetOrCreate(1, "a", 0)
	if _, _, st := s.ReserveIdempotentOrder(1, "r1", "x", "p", "steam", "hash"); st != OrderReserved {
		t.Fatalf("first reserve = %d", st)
	}
	if _, _, st := s.ReserveIdempotentOrder(1, "r1", "x", "p", "steam", "hash"); st != OrderConflict {
		t.Fatalf("in-flight duplicate must conflict, got %d", st)
	}
	s.RecordIdempotentOrder(PaymentOrderRecord{RequestID: "r1", PlayerID: 1, ReceiptHash: "hash"})
	if _, _, st := s.ReserveIdempotentOrder(1, "r1", "x", "p", "steam", "hash"); st != OrderReplay {
		t.Fatalf("settled same request must replay, got %d", st)
	}
	if _, _, st := s.ReserveIdempotentOrder(1, "r2", "x", "p", "steam", "hash"); st != OrderConflict {
		t.Fatalf("reused receipt must conflict, got %d", st)
	}
}
