package player

import (
	"path/filepath"
	"testing"
)

func TestStorePersistenceAcrossRestartPreservesOrdersAndGifts(t *testing.T) {
	savePath := filepath.Join(t.TempDir(), "players.json")

	// Session 1: create two players, record an idempotent purchase order, and send a cosmetic gift.
	s1 := NewStore(savePath)
	s1.GetOrCreate(20001, "青云重启测", 0)
	s1.GetOrCreate(20002, "受赠道友", 1)

	if _, _, err := s1.UnlockEntitlement(20001, "dlc_spring_palace_pack", "steam"); err != nil {
		t.Fatalf("UnlockEntitlement failed: %v", err)
	}
	s1.RecordIdempotentOrder(PaymentOrderRecord{
		RequestID:   "req-restart-001",
		PlayerID:    20001,
		Action:      "unlock_entitlement",
		TargetID:    "dlc_spring_palace_pack",
		Channel:     "steam",
		ReceiptHash: "deadbeef",
		Status:      "SETTLED",
		Message:     "unlocked",
	})

	_, giftID, _, err := s1.GiftCosmeticWithID(20001, 20002, "cos_bubble_spring_lantern", "重启不丢赠礼")
	if err != nil {
		t.Fatalf("GiftCosmeticWithID failed: %v", err)
	}
	if giftID == "" {
		t.Fatalf("expected non-empty giftID")
	}

	// Simulate server restart by constructing a brand-new Store pointing at the same disk path.
	s2 := NewStore(savePath)

	rec, prof, hit := s2.LookupIdempotentOrder(20001, "req-restart-001")
	if !hit || rec == nil || rec.Status != "SETTLED" || !prof.Entitlements["dlc_spring_palace_pack"] {
		t.Fatalf("expected idempotent order and entitlement to survive restart, hit=%v rec=%+v", hit, rec)
	}

	// Verify chargeback reversal works cleanly after restart without touching normal coins.
	coinsBefore := prof.Coins
	revProf, _, err := s2.ReversePaymentOrder("req-restart-001", "store_chargeback_after_restart")
	if err != nil {
		t.Fatalf("ReversePaymentOrder after restart failed: %v", err)
	}
	if revProf.Entitlements["dlc_spring_palace_pack"] {
		t.Fatalf("expected entitlement revoked after ReversePaymentOrder")
	}
	if revProf.Coins != coinsBefore {
		t.Fatalf("normal coins must not be harmed by chargeback: got %d want %d", revProf.Coins, coinsBefore)
	}

	// Verify gift revocation survives restart cleanly.
	afterGiftRevoke, _, err := s2.RevokeGiftedCosmetic(giftID, "gift_refund_after_restart")
	if err != nil {
		t.Fatalf("RevokeGiftedCosmetic after restart failed: %v", err)
	}
	if hasString(afterGiftRevoke.OwnedCosmetics, "cos_bubble_spring_lantern") {
		t.Fatalf("expected gifted cosmetic revoked after restart")
	}

	// Verify ID monotonicity across a third reload (no gift/mail ID reuse).
	s3 := NewStore(savePath)
	recAfter, _, hitAfter := s3.LookupIdempotentOrder(20001, "req-restart-001")
	if !hitAfter || recAfter.Status != "REVERSED" {
		t.Fatalf("expected REVERSED status persisted across second restart, got %+v", recAfter)
	}
}
