package room

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"time"

	fishingpb "buyu_fishing/pb"
)

const (
	shareCodeAlphabet       = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789" // unambiguous 32-char alphabet (no 0/O/1/I)
	BlitzDurationMs         = uint64(90 * 1000)                  // 90-second Blitz Climax mode
	BlitzStartAmmoCoins     = int64(15000)                       // free fair Blitz ammo (never touches wallet)
	CoopResonanceMax        = uint32(100)
	CoopUltimateCooldownMs  = uint64(18000)
)

// PveWorkshopTemplate defines a player-authored or streamer-curated PVE tactical rule template with a 6-char share code.
type PveWorkshopTemplate struct {
	Code                 string  `json:"code"` // 6-char code e.g. "WK8L2P"
	Title                string  `json:"title"`
	CreatorID            uint64  `json:"creator_id"`
	CreatorName          string  `json:"creator_name"`
	SeaZone              uint32  `json:"sea_zone"`               // 1..4
	BotPersonality       string  `json:"bot_personality"`        // "balanced" | "aggressive_boss" | "tactical_coop" | "trickster_feint"
	TidePaceMult         float64 `json:"tide_pace_mult"`         // clamped [0.75, 1.60]
	BossRageMult         float64 `json:"boss_rage_mult"`         // clamped [0.75, 1.60]
	SuperWeaponMult      float64 `json:"super_weapon_mult"`      // clamped [0.80, 1.80]
	EnableFreeLLMAdvisor bool    `json:"enable_free_llm_advisor"`
	FunMutator           string  `json:"fun_mutator"` // "none" | "giant_golden_koi" | "double_vortex" | "mirror_frenzy"
	CreatedAtSec         int64   `json:"created_at_sec"`
}

// SeedDuelRecord stores a 6-char same-seed provocation challenge generated at match/Blitz settlement.
type SeedDuelRecord struct {
	DuelCode       string `json:"duel_code"` // 6-char code e.g. "PK7M9Q"
	Seed           int64  `json:"seed"`
	SeaZone        uint32 `json:"sea_zone"`
	Mode           string `json:"mode"` // "blitz_90s" | "standard"
	ChallengerID   uint64 `json:"challenger_id"`
	ChallengerName string `json:"challenger_name"`
	TargetScore    int64  `json:"target_score"`
	TemplateCode   string `json:"template_code,omitempty"`
	CreatedAtSec   int64  `json:"created_at_sec"`
}

// BlitzRoomState tracks an active 90-second Blitz Climax session.
type BlitzRoomState struct {
	StartedAtMs    uint64 `json:"started_at_ms"`
	EndsAtMs       uint64 `json:"ends_at_ms"`
	Seed           int64  `json:"seed"`
	DuelCode       string `json:"duel_code,omitempty"`
	ChallengerName string `json:"challenger_name,omitempty"`
	TargetScore    int64  `json:"target_score,omitempty"`
	Settled        bool   `json:"settled"`
	GeneratedDuel  string `json:"generated_duel_code,omitempty"`
	finalResult    *BlitzSettleResult
	waveRNG        *rand.Rand
}

// CoopUltimateResult reports the full-screen Four-Seas Dragon Soul Resonance Ultimate outcome.
type CoopUltimateResult struct {
	RoomID          uint64   `json:"room_id"`
	TriggerSeat     uint32   `json:"trigger_seat"`
	PartnerSummary  string   `json:"partner_summary"`
	SweptFishCount  int      `json:"swept_fish_count"`
	BossArmorDamage uint32   `json:"boss_armor_damage"`
	TotalBonusCoins int64    `json:"total_bonus_coins"`
	HighlightTitle  string   `json:"highlight_title"`
	SweptFishIDs    []uint64 `json:"swept_fish_ids"`
}

// BlitzSettleResult reports 90s Blitz Climax settlement + newly generated 6-char Seed Duel provocation code.
type BlitzSettleResult struct {
	RoomID          uint64 `json:"room_id"`
	FinalScore      int64  `json:"final_score"`
	TargetScore     int64  `json:"target_score"`
	BeatChallenger  bool   `json:"beat_challenger"`
	ChallengerName  string `json:"challenger_name,omitempty"`
	LeisureReward   int64  `json:"leisure_reward_coins"`
	DuelCode        string `json:"duel_code"`
	Seed            int64  `json:"seed"`
	SummaryHeadline string `json:"summary_headline"`
}

func makeShareCode(prefix string, seedBytes []byte) string {
	sum := sha256.Sum256(seedBytes)
	var b [6]byte
	start := 0
	if len(prefix) == 2 {
		b[0] = prefix[0]
		b[1] = prefix[1]
		start = 2
	}
	for i := start; i < 6; i++ {
		b[i] = shareCodeAlphabet[int(sum[i])%len(shareCodeAlphabet)]
	}
	return string(b[:])
}

func normalizeCode(raw string) string {
	return strings.ToUpper(strings.TrimSpace(raw))
}

func defaultCuratedWorkshopTemplates() []*PveWorkshopTemplate {
	return []*PveWorkshopTemplate{
		{
			Code:                 "WK8L2P",
			Title:                "卧龙军师·快慢双脑智斗局",
			CreatorName:          "官方精选工坊",
			SeaZone:              2,
			BotPersonality:       "tactical_coop",
			TidePaceMult:         1.15,
			BossRageMult:         1.10,
			SuperWeaponMult:      1.20,
			EnableFreeLLMAdvisor: true,
			FunMutator:           "none",
			CreatedAtSec:         1735000000,
		},
		{
			Code:                 "WK9B4M",
			Title:                "满屏锦鲤·超武连环爽局",
			CreatorName:          "主播整活精选",
			SeaZone:              2,
			BotPersonality:       "balanced",
			TidePaceMult:         1.35,
			BossRageMult:         1.00,
			SuperWeaponMult:      1.55,
			EnableFreeLLMAdvisor: true,
			FunMutator:           "giant_golden_koi",
			CreatedAtSec:         1735000000,
		},
		{
			Code:                 "WK3Z7R",
			Title:                "东海怒涛·高频弹反斩龙局",
			CreatorName:          "硬核挑战工坊",
			SeaZone:              4,
			BotPersonality:       "aggressive_boss",
			TidePaceMult:         1.20,
			BossRageMult:         1.45,
			SuperWeaponMult:      1.25,
			EnableFreeLLMAdvisor: true,
			FunMutator:           "double_vortex",
			CreatedAtSec:         1735000000,
		},
	}
}

// The room mode and validated template are immutable after publication.
// Practice rooms must never spend bag items or credit regular capture rewards.
func (r *Room) usesPracticeChips() bool {
	return r.workshopTemplate != nil || r.blitz != nil
}

func (r *Room) tideDuration(ms uint32) uint32 {
	if r.workshopTemplate == nil {
		return ms
	}
	return uint32(float64(ms) / r.workshopTemplate.TidePaceMult)
}

// Scale reach, never the currency multiplier or the free sweep payout cap.
func (r *Room) weaponRange(base float64) float64 {
	if r.workshopTemplate == nil {
		return base
	}
	return base * r.workshopTemplate.SuperWeaponMult
}

// SanitizeWorkshopTemplate strictly clamps all user sliders to safe anti-farming bounds.
func SanitizeWorkshopTemplate(in PveWorkshopTemplate) PveWorkshopTemplate {
	out := in
	out.Title = strings.TrimSpace(out.Title)
	if out.Title == "" {
		out.Title = "仙海自创战术工坊"
	}
	if r := []rune(out.Title); len(r) > 20 {
		out.Title = string(r[:20])
	}
	if out.SeaZone < 1 || out.SeaZone > 4 {
		out.SeaZone = 1
	}
	switch out.BotPersonality {
	case "balanced", "aggressive_boss", "tactical_coop", "trickster_feint":
	default:
		out.BotPersonality = "balanced"
	}
	out.TidePaceMult = clampFloat(out.TidePaceMult, 0.75, 1.60, 1.0)
	out.BossRageMult = clampFloat(out.BossRageMult, 0.75, 1.60, 1.0)
	out.SuperWeaponMult = clampFloat(out.SuperWeaponMult, 0.80, 1.80, 1.0)
	switch out.FunMutator {
	case "none", "giant_golden_koi", "double_vortex", "mirror_frenzy":
	default:
		out.FunMutator = "none"
	}
	return out
}

func clampFloat(v, lo, hi, def float64) float64 {
	if v == 0 {
		return def
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func (m *Manager) initSignatureRegistriesLocked() {
	if m.roomCodes == nil {
		m.roomCodes = make(map[string]uint64)
	}
	if m.workshopTemplates == nil {
		m.workshopTemplates = make(map[string]*PveWorkshopTemplate)
		for _, t := range defaultCuratedWorkshopTemplates() {
			m.workshopTemplates[t.Code] = t
		}
	}
	if m.seedDuels == nil {
		m.seedDuels = make(map[string]*SeedDuelRecord)
	}
}

func (m *Manager) assignRoomCodeLocked(r *Room) string {
	m.initSignatureRegistriesLocked()
	if r.roomCode != "" {
		return r.roomCode
	}
	for salt := 0; salt < 64; salt++ {
		code := makeShareCode("RM", []byte(fmt.Sprintf("room:%d:%d:%d", m.bootNonce, r.id, salt)))
		if _, exists := m.roomCodes[code]; !exists {
			r.roomCode = code
			m.roomCodes[code] = r.id
			if r.roomSeed == 0 {
				r.roomSeed = time.Now().UnixNano() + int64(r.id)*7919
			}
			return code
		}
	}
	r.roomCode = fmt.Sprintf("RM%04d", r.id%10000)
	m.roomCodes[r.roomCode] = r.id
	return r.roomCode
}

// ListWorkshopTemplates returns all curated & player-saved PVE templates in a deterministic flat array.
func (m *Manager) ListWorkshopTemplates() []PveWorkshopTemplate {
	m.mu.Lock()
	m.initSignatureRegistriesLocked()
	out := make([]PveWorkshopTemplate, 0, len(m.workshopTemplates))
	for _, t := range m.workshopTemplates {
		out = append(out, *t)
	}
	m.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAtSec != out[j].CreatedAtSec {
			return out[i].CreatedAtSec > out[j].CreatedAtSec
		}
		return out[i].Code < out[j].Code
	})
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

// SaveWorkshopTemplate validates, clamps, and stores a custom PVE template, returning its 6-char share code.
func (m *Manager) SaveWorkshopTemplate(playerID uint64, creatorName string, in PveWorkshopTemplate) (PveWorkshopTemplate, error) {
	if playerID == 0 {
		return PveWorkshopTemplate{}, errors.New("player_id is required")
	}
	clean := SanitizeWorkshopTemplate(in)
	clean.CreatorID = playerID
	if strings.TrimSpace(creatorName) != "" {
		clean.CreatorName = creatorName
	} else if clean.CreatorName == "" {
		clean.CreatorName = fmt.Sprintf("渔仙%d", playerID%10000)
	}
	clean.CreatedAtSec = time.Now().Unix()

	seed := fmt.Sprintf("wk:%d:%s:%d", playerID, clean.Title, clean.CreatedAtSec)
	if _, err := m.issueShare("WK", seed, &clean, nil); err != nil {
		return PveWorkshopTemplate{}, err
	}
	return clean, nil
}

// GetWorkshopTemplate looks up a 6-char custom PVE template code.
func (m *Manager) GetWorkshopTemplate(code string) (PveWorkshopTemplate, bool) {
	c := normalizeCode(code)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.initSignatureRegistriesLocked()
	t, ok := m.workshopTemplates[c]
	if !ok || t == nil {
		return PveWorkshopTemplate{}, false
	}
	return *t, true
}

// JoinWorkshopTemplateRoom creates or joins a multiplayer room running the specified 6-char PVE template.
func (m *Manager) JoinWorkshopTemplateRoom(
	ctx context.Context,
	playerID uint64,
	displayName string,
	portrait uint32,
	templateCode string,
	privateRoom bool,
	host string,
	tcpPort, wsPort uint32,
) (*fishingpb.JoinSeaResponse, PveWorkshopTemplate, string, error) {
	tpl, ok := m.GetWorkshopTemplate(templateCode)
	if !ok {
		return nil, PveWorkshopTemplate{}, "", fmt.Errorf("未找到 6 位工坊码「%s」对应的战术模板", normalizeCode(templateCode))
	}
	allowBots := true
	resp, err := m.AllocateSeatWithOptions(ctx, &fishingpb.JoinSeaRequest{
		PlayerId:      playerID,
		DisplayName:   displayName,
		PortraitIndex: portrait,
		SeaZone:       fishingpb.FishingSeaZone(tpl.SeaZone),
	}, JoinRoomOptions{
		PrivateRoom:  true, // Workshop rooms isolate custom rules cleanly from standard public matchmaking
		AllowBots:    &allowBots,
		TemplateCode: tpl.Code,
	}, host, tcpPort, wsPort)
	if err != nil {
		return nil, PveWorkshopTemplate{}, "", err
	}
	roomCode := m.GetRoomCode(resp.RoomId)
	return resp, tpl, roomCode, nil
}

// GetRoomCode returns the 6-char room code for roomID.
func (m *Manager) GetRoomCode(roomID uint64) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rooms[roomID]
	if !ok {
		return ""
	}
	return m.assignRoomCodeLocked(r)
}

// PreviewShare resolves only the art destination. No seat, timer, ticket or
// wallet is touched while a friend downloads the sea or cancels the dialog.
func (m *Manager) PreviewShare(raw string) (string, uint32, bool) {
	code := normalizeCode(raw)
	if len(code) != 6 {
		return "", 0, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if t := m.workshopTemplates[code]; t != nil {
		return "workshop", t.SeaZone, true
	}
	if d := m.seedDuels[code]; d != nil {
		return "seed_duel", d.SeaZone, true
	}
	if r := m.rooms[m.roomCodes[code]]; r != nil && r.tournament == nil {
		return "room", uint32(r.seaCfg.Zone), true
	}
	return "", 0, false
}

// JoinBySixCharCode routes any 6-char code automatically:
//   - "RMxxxx" -> joins that active multiplayer room directly
//   - "WKxxxx" -> creates/joins a room running that Custom PVE Workshop Template
//   - "PKxxxx" -> launches a 90s Blitz Climax Seed Duel against the challenger's exact seed & score
func (m *Manager) JoinBySixCharCode(
	ctx context.Context,
	playerID uint64,
	displayName string,
	portrait uint32,
	rawCode string,
	host string,
	tcpPort, wsPort uint32,
) (*fishingpb.JoinSeaResponse, string, string, error) {
	code := normalizeCode(rawCode)
	if len(code) != 6 {
		return nil, "", "", errors.New("请输入有效的 6 位开黑码 / 工坊码 / 挑衅码")
	}
	if strings.HasPrefix(code, "WK") {
		resp, tpl, rCode, err := m.JoinWorkshopTemplateRoom(ctx, playerID, displayName, portrait, code, true, host, tcpPort, wsPort)
		if err != nil {
			return nil, "", "", err
		}
		return resp, "workshop", fmt.Sprintf("已按工坊码【%s】开启「%s」（房间码 %s）", tpl.Code, tpl.Title, rCode), nil
	}
	if strings.HasPrefix(code, "PK") {
		resp, duel, rCode, err := m.StartBlitzClimaxRoom(ctx, playerID, displayName, portrait, 0, code, host, tcpPort, wsPort)
		if err != nil {
			return nil, "", "", err
		}
		return resp, "seed_duel", fmt.Sprintf("已接受【%s】同图残局挑衅（目标 %d 分 · 房间码 %s）", duel.ChallengerName, duel.TargetScore, rCode), nil
	}

	m.mu.Lock()
	m.initSignatureRegistriesLocked()
	rid, ok := m.roomCodes[code]
	m.mu.Unlock()
	if !ok || rid == 0 {
		return nil, "", "", fmt.Errorf("6 位房间码「%s」不存在或已散桌", code)
	}
	resp, err := m.AllocateSeatWithOptions(ctx, &fishingpb.JoinSeaRequest{
		PlayerId:        playerID,
		DisplayName:     displayName,
		PortraitIndex:   portrait,
		PreferredRoomId: rid,
	}, JoinRoomOptions{}, host, tcpPort, wsPort)
	if err != nil {
		return nil, "", "", err
	}
	return resp, "room", fmt.Sprintf("已通过 6 位码【%s】直达好友渔桌 #%d", code, resp.RoomId), nil
}

// addCoopResonanceLocked charges the Four-Seas Dragon Soul Resonance gauge when teammates (or solo player + Companion Pet/AI) coordinate.
func (r *Room) addCoopResonanceLocked(seatIdx uint32, baseGain uint32, nowMs uint64) *fishingpb.FishingEmoteBroadcast {
	if baseGain == 0 || r.coopResonancePct >= CoopResonanceMax {
		return nil
	}
	if r.coopContributors == nil {
		r.coopContributors = make(map[uint32]uint64)
	}
	r.coopContributors[seatIdx] = nowMs

	// Count active contributors within 5s synergy window; in solo play, the player's free Companion Pet counts as an active synergy partner!
	recentDistinct := 0
	humans, _ := r.countSeatsLocked()
	for sIdx, ts := range r.coopContributors {
		if nowMs >= ts && nowMs-ts <= 5000 {
			recentDistinct++
		} else {
			delete(r.coopContributors, sIdx)
		}
	}
	gain := baseGain
	if recentDistinct >= 2 || humans == 1 {
		// 1+1 > 3 synergy acceleration when teammates (or solo Companion Pet + Guardian) chain together!
		gain = gain * 145 / 100
		if gain <= baseGain {
			gain = baseGain + 1
		}
	}
	prev := r.coopResonancePct
	next := prev + gain
	if next > CoopResonanceMax {
		next = CoopResonanceMax
	}
	r.coopResonancePct = next
	if prev < CoopResonanceMax && next == CoopResonanceMax {
		sr := &r.seats[seatIdx]
		return makeTableEventEmote(r.id, seatIdx, sr.playerID, sr.displayName, "event:coop_resonance_ready", map[string]any{
			"room_id":       r.id,
			"resonance_pct": CoopResonanceMax,
			"ready":         true,
		}, nowMs)
	}
	return nil
}

// TriggerDragonSoulCoopUltimate executes Signature Feature #1: "四海龙魂合击阵" 1+1>3 full-screen co-op ultimate!
func (m *Manager) TriggerDragonSoulCoopUltimate(roomID, playerID uint64) (CoopUltimateResult, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return CoopUltimateResult{}, err
	}
	nowMs := m.nowMs()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID {
		r.mu.Unlock()
		return CoopUltimateResult{}, errors.New("seat changed")
	}
	if r.coopResonancePct < CoopResonanceMax {
		cur := r.coopResonancePct
		r.mu.Unlock()
		return CoopUltimateResult{}, fmt.Errorf("四海龙魂共鸣槽尚未蓄满（当前 %d%% / 100%%），与同桌队友或陪伴灵宠协同集火即可充满", cur)
	}
	if r.lastCoopUltimateMs > 0 && nowMs < r.lastCoopUltimateMs+CoopUltimateCooldownMs && !m.Deterministic {
		r.mu.Unlock()
		return CoopUltimateResult{}, errors.New("四海龙魂合击阵余威尚在冷却中")
	}

	r.coopResonancePct = 0
	r.lastCoopUltimateMs = nowMs
	r.coopContributors = make(map[uint32]uint64)

	// Build partner summary: multi-human teammates OR solo Companion Pet + Classical Guardian AI parity!
	var partners []string
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		if i != seatIdx && r.seats[i].occupied {
			partners = append(partners, r.seats[i].displayName)
		}
	}
	petTitle := "灵汐小玄龟"
	if m.store != nil {
		switch m.store.GetEquippedCompanionPet(playerID) {
		case "cos_pet_fortune_koi":
			petTitle = "锦鲤团团"
		case "cos_pet_jade_qilin":
			petTitle = "青玉小瑞麟"
		case "cos_pet_crystal_kun":
			petTitle = "琉璃幻海鲲"
		}
	}
	partnerSummary := fmt.Sprintf("伴宠【%s】协同合击", petTitle)
	if len(partners) > 0 {
		partnerSummary = fmt.Sprintf("与【%s】+%s 四海同心合击", strings.Join(partners, "、"), petTitle)
	}

	bet := maxU32(1, seat.cannonBet)
	// Fair bounded payout budget (1+1>3 burst spectacle while keeping overall RTP strictly balanced)
	maxBonusCap := int64(bet) * 72
	var totalBonus int64
	var bossDmg uint32
	var sweptIDs []uint64
	var captures []*fishingpb.FishingCaptureBroadcast
	type catchRec struct {
		spIdx  uint32
		actor  string
		reward int64
	}
	var caught []catchRec

	// Sort fishes by multiplier descending so the Dragon Soul sweep prioritizes high-highlight targets cleanly
	type fishCand struct {
		fid uint64
		f   *fishRecord
	}
	cands := make([]fishCand, 0, len(r.fishes))
	for fid, f := range r.fishes {
		cands = append(cands, fishCand{fid: fid, f: f})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].f.species.IsBoss != cands[j].f.species.IsBoss {
			return cands[i].f.species.IsBoss
		}
		return cands[i].f.species.Multiplier > cands[j].f.species.Multiplier
	})

	for _, c := range cands {
		if c.f.species.IsBoss {
			if c.f.info.CurHp > 1 {
				dmg := bet * 45
				if dmg >= c.f.info.CurHp {
					dmg = c.f.info.CurHp - 1
				}
				c.f.info.CurHp -= dmg
				c.f.exposedPct = 35
				c.f.exposedUntilMs = nowMs + BossExposeDurationMs
				bossDmg += dmg
				captures = append(captures, &fishingpb.FishingCaptureBroadcast{
					RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
					FishId: c.fid, Captured: false, FishCurHp: c.f.info.CurHp, FishMaxHp: c.f.info.MaxHp,
					IsBoss: true, PlayerCoins: seat.coins, ServerTimeMs: nowMs,
				})
			}
			continue
		}
		if len(sweptIDs) >= 9 || totalBonus >= maxBonusCap {
			continue
		}
		rw := int64(bet) * int64(c.f.species.Multiplier)
		if totalBonus+rw > maxBonusCap {
			rw = maxBonusCap - totalBonus
		}
		if rw <= 0 {
			continue
		}
		totalBonus += rw
		sweptIDs = append(sweptIDs, c.fid)
		seat.totalCaught++
		caught = append(caught, catchRec{spIdx: c.f.species.Index, actor: c.f.species.ActorID, reward: rw})
		delete(r.fishes, c.fid)
		captures = append(captures, &fishingpb.FishingCaptureBroadcast{
			RoomId: r.id, SeatIndex: seatIdx, PlayerId: seat.playerID,
			FishId: c.fid, Captured: true, RewardCoins: rw, PlayerCoins: seat.coins + totalBonus,
			ServerTimeMs: nowMs,
		})
	}
	if totalBonus == 0 {
		// Even on a sparse wave, guarantee an exciting minimum Dragon Soul resonance blessing
		totalBonus = int64(bet) * 18
	}
	seat.coins += totalBonus
	seat.coinsWon += totalBonus

	// Also gift human teammates at the table a 20% synergy cheer bonus so co-op feels truly 1+1>3!
	var seatUpds []*fishingpb.FishingSeatUpdate
	teammateShare := maxI64(int64(bet)*4, totalBonus/5)
	for i := uint32(0); i < MaxSeatsPerRoom; i++ {
		sr := &r.seats[i]
		if !sr.occupied {
			continue
		}
		if i != seatIdx && !sr.isBot {
			sr.coins += teammateShare
			sr.coinsWon += teammateShare
		}
		seatUpds = append(seatUpds, &fishingpb.FishingSeatUpdate{
			RoomId: r.id, SeatIndex: i, Occupied: true, Seat: sr.toProto(i), ServerTimeMs: nowMs,
		})
	}

	res := CoopUltimateResult{
		RoomID:          r.id,
		TriggerSeat:     seatIdx,
		PartnerSummary:  partnerSummary,
		SweptFishCount:  len(sweptIDs),
		BossArmorDamage: bossDmg,
		TotalBonusCoins: totalBonus,
		HighlightTitle:  "四海同心 · 龙魂合击",
		SweptFishIDs:    sweptIDs,
	}
	ultEv := makeTableEventEmote(r.id, seatIdx, seat.playerID, seat.displayName, "event:dragon_soul_ultimate", res, nowMs)
	targets := r.allSendersLocked()
	r.mu.Unlock()

	if m.store != nil && !r.usesPracticeChips() && r.tournament == nil {
		for _, rec := range caught {
			m.store.RecordCapture(playerID, rec.spIdx, rec.actor, rec.reward, false, 0, 0)
		}
	}
	broadcast(targets, ultEv)
	for _, capMsg := range captures {
		broadcast(targets, capMsg)
	}
	for _, su := range seatUpds {
		broadcast(targets, su)
	}
	return res, nil
}

func maxI64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// StartBlitzClimaxRoom launches Signature Feature #3: 90-second instant-climax mode (or replays a friend's 6-char Seed Duel!).
func (m *Manager) StartBlitzClimaxRoom(
	ctx context.Context,
	playerID uint64,
	displayName string,
	portrait uint32,
	seaZone uint32,
	duelCode string,
	host string,
	tcpPort, wsPort uint32,
) (*fishingpb.JoinSeaResponse, SeedDuelRecord, string, error) {
	if playerID == 0 {
		return nil, SeedDuelRecord{}, "", errors.New("player_id is required")
	}
	m.releaseStaleSeats(playerID, func(*Room) bool { return false })
	prof := m.store.GetOrCreate(playerID, displayName, portrait)
	cLevel, cPower := m.store.GetCannonLevelAndPower(playerID, prof.EquippedCannon)

	var duel SeedDuelRecord
	seed := time.Now().UnixNano() ^ int64(playerID*2654435761)
	if strings.TrimSpace(duelCode) != "" {
		c := normalizeCode(duelCode)
		m.mu.Lock()
		m.initSignatureRegistriesLocked()
		rec, ok := m.seedDuels[c]
		m.mu.Unlock()
		if !ok || rec == nil {
			return nil, SeedDuelRecord{}, "", fmt.Errorf("未找到 6 位同图挑衅码「%s」", c)
		}
		duel = *rec
		seed = duel.Seed
		seaZone = duel.SeaZone
	}
	cfg, ok := SeaConfigs[fishingpb.FishingSeaZone(seaZone)]
	if !ok {
		seaZone = uint32(fishingpb.FishingSeaZone_SEA_CORAL)
		cfg = SeaConfigs[fishingpb.FishingSeaZone_SEA_CORAL]
	}

	m.mu.Lock()
	id := m.nextRoomID.Add(1)
	nowMs := m.nowMs()
	r := &Room{
		id:           id,
		seaCfg:       cfg,
		isPrivate:    true,
		hostPlayerID: playerID,
		allowBots:    true,
		roomSeed:     seed,
		coopResonancePct: 65, // Blitz opens pre-charged at 65% resonance for instant climax pacing!
		blitz: &BlitzRoomState{
			StartedAtMs:    nowMs,
			waveRNG:        rand.New(rand.NewSource(seed)),
			EndsAtMs:       nowMs + BlitzDurationMs,
			Seed:           seed,
			DuelCode:       duel.DuelCode,
			ChallengerName: duel.ChallengerName,
			TargetScore:    duel.TargetScore,
		},
		fishes:     make(map[uint64]*fishRecord),
		bullets:    make(map[uint64]*bulletRecord),
		swords:     make(map[uint64]*swordRecord),
		redPackets: make(map[uint64]*redPacketRecord),
		rng:        rand.New(rand.NewSource(seed ^ 0x41dca751)),
	}
	roomCode := m.assignRoomCodeLocked(r)
	r.reserveSeatLocked(0, playerID, prof.DisplayName, prof.PortraitIndex, prof.EquippedCannon, cLevel, cPower, BlitzStartAmmoCoins)
	r.seats[0].equippedSeaSeal = prof.EquippedSeaSeal
	r.seats[0].laserReady = true // Opening climax gift: instant Azure Dragon Laser ready!
	r.seats[0].laserBet = maxU32(cfg.MinBet, cfg.MaxBet/4)
	r.seats[0].spiritEnergy = 80
	// Deterministic opening climax tide + exposed Boss
	r.spawnChoreographedFormationLocked(nowMs, "锦鲤长河")
	r.newBountyWithRNGLocked(nowMs, r.blitz.waveRNG)
	r.spawnWaveWithRNGLocked(nowMs, 4, true, r.blitz.waveRNG)
	for _, f := range r.fishes {
		if f.species.IsBoss {
			f.exposedPct = 35
			f.exposedUntilMs = nowMs + 12000
		}
	}
	m.rooms[id] = r
	m.mu.Unlock()

	deadline := time.Now().Unix() + TicketTTLSec
	payload, sig := m.signTicket(r.id, playerID, 0, deadline)
	return &fishingpb.JoinSeaResponse{
		Code:              0,
		RoomId:            r.id,
		SeaZone:           r.seaCfg.Zone,
		SeatIndex:         0,
		BattleHost:        host,
		BattleTcpPort:     tcpPort,
		BattleWsPort:      wsPort,
		TicketPayload:     payload,
		TicketSignature:   sig,
		TicketDeadlineSec: deadline,
	}, duel, roomCode, nil
}

// Only the scheduled waves and bounties consume waveRNG. Shots, bot choices,
// skills and the number of surviving fish cannot move the next duel wave.
// Server ticks may arrive late, so anchor spawn times to the run's own clock.
func (r *Room) advanceBlitzWavesLocked(nowMs uint64) ([]*fishingpb.FishSpawnBatch, *fishingpb.FishingBountyNotify) {
	b := r.blitz
	if b.Settled || nowMs >= b.EndsAtMs || nowMs <= b.StartedAtMs {
		return nil, nil
	}
	const interval = 5000
	var waves []*fishingpb.FishSpawnBatch
	var notice *fishingpb.FishingBountyNotify
	for r.waveCount < (nowMs-b.StartedAtMs)/interval {
		r.waveCount++
		offset := r.waveCount * interval
		at := b.StartedAtMs + offset
		if offset%BountyDurationMs == 0 {
			notice = &fishingpb.FishingBountyNotify{RoomId: r.id, Bounty: r.newBountyWithRNGLocked(at, b.waveRNG), ServerTimeMs: nowMs}
		}
		var wave *fishingpb.FishSpawnBatch
		switch offset {
		case 25000:
			wave = r.spawnFormationLocked(at, "双龙戏珠")
		case 55000:
			wave = r.spawnFormationLocked(at, "灵龟护阵")
		case 80000:
			wave = r.spawnFormationLocked(at, "一网打尽潮")
		default:
			wave = r.spawnWaveWithRNGLocked(at, 3, offset%30000 == 0, b.waveRNG)
		}
		wave.ServerTimeMs = nowMs
		if wave.BossIncoming || wave.FormationName != "" {
			r.notifyBotsWaveEventLocked(wave.BossIncoming, wave.FormationName != "", nowMs)
		}
		waves = append(waves, wave)
	}
	return waves, notice
}

// SettleBlitzAndIssueDuelCode settles a 90s Blitz Climax (or standard match) and mints a 6-char same-seed Duel Code!
func (m *Manager) SettleBlitzAndIssueDuelCode(roomID, playerID uint64) (BlitzSettleResult, error) {
	r, seatIdx, err := m.findPlayerRoom(roomID, playerID)
	if err != nil {
		return BlitzSettleResult{}, err
	}
	r.duelMu.Lock()
	defer r.duelMu.Unlock()
	r.mu.Lock()
	seat := &r.seats[seatIdx]
	if !seat.occupied || seat.playerID != playerID || (r.blitz != nil && playerID != r.hostPlayerID) {
		r.mu.Unlock()
		return BlitzSettleResult{}, errors.New("only the seated challenger can settle this run")
	}
	if r.blitz != nil && r.blitz.finalResult != nil {
		result := *r.blitz.finalResult
		r.mu.Unlock()
		return result, nil
	}
	score := seat.coinsWon
	if score <= 0 && seat.coins > BlitzStartAmmoCoins {
		score = seat.coins - BlitzStartAmmoCoins
	}
	if score < 100 {
		score = maxI64(100, int64(seat.totalCaught)*int64(maxU32(1, r.seaCfg.MinBet))*5)
	}
	seed := r.roomSeed
	if seed == 0 {
		seed = int64(r.id) * 1315423911
	}
	seaZone := uint32(r.seaCfg.Zone)
	challenger := seat.displayName
	var targetScore int64
	var challengerName string
	var leisureReward int64
	early := false
	mode := "standard"
	tplCode := ""
	if r.workshopTemplate != nil {
		tplCode = r.workshopTemplate.Code
	}
	if r.blitz != nil {
		mode = "blitz_90s"
		targetScore = r.blitz.TargetScore
		challengerName = r.blitz.ChallengerName
		// Early exit still gets a share card and returns a trial pet. Only
		// a played, complete server-timed run earns the leisure grant.
		early = m.nowMs() < r.blitz.EndsAtMs
		if !early && seat.shotsFired > 0 {
			leisureReward = 1800
			if targetScore > 0 && score > targetScore {
				leisureReward = 2600
			}
		}
	}
	r.mu.Unlock()

	duelCode, err := m.issueShare("PK", fmt.Sprintf("duel:%d:%d:%d", seed, playerID, score), nil, &SeedDuelRecord{
		Seed:           seed,
		SeaZone:        seaZone,
		Mode:           mode,
		ChallengerID:   playerID,
		ChallengerName: challenger,
		TargetScore:    score,
		TemplateCode:   tplCode,
		CreatedAtSec:   time.Now().Unix(),
	})
	if err != nil {
		return BlitzSettleResult{}, err
	}

	if leisureReward > 0 && m.store != nil {
		m.store.AddCoins(playerID, leisureReward)
		m.store.Flush()
	}

	beat := targetScore > 0 && score > targetScore
	headline := fmt.Sprintf("90 秒极速高潮局爆砍 %d 分！复制 6 位挑衅码【%s】邀好友同种子鱼潮一决高下！", score, duelCode)
	if targetScore > 0 {
		if beat {
			headline = fmt.Sprintf("挑衅反杀成功！%d 分超越【%s】(%d 分)！新挑衅码【%s】", score, challengerName, targetScore, duelCode)
		} else {
			headline = fmt.Sprintf("本局斩获 %d 分（距【%s】同种子纪录 %d 分一步之遥）！复仇码【%s】", score, challengerName, targetScore, duelCode)
		}
	}
	if early {
		headline = fmt.Sprintf("本次提前离桌，共 %d 分。分享码【%s】，打满 90 秒可获休闲奖励。", score, duelCode)
	}
	result := BlitzSettleResult{
		RoomID:          r.id,
		FinalScore:      score,
		TargetScore:     targetScore,
		BeatChallenger:  beat,
		ChallengerName:  challengerName,
		LeisureReward:   leisureReward,
		DuelCode:        duelCode,
		Seed:            seed,
		SummaryHeadline: headline,
	}
	r.mu.Lock()
	if r.blitz != nil {
		r.blitz.Settled = true
		r.blitz.GeneratedDuel = duelCode
		r.blitz.finalResult = &result
	}
	r.mu.Unlock()
	return result, nil
}
