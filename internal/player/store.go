package player

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type CannonState struct {
	CannonID uint32 `json:"cannon_id"` // 1..6
	Name     string `json:"name"`
	Unlocked bool   `json:"unlocked"`
	Level    uint32 `json:"level"`
	PowerPct uint32 `json:"power_pct"` // Bonus capture power %
}

type EncyclopediaEntry struct {
	SpeciesIndex uint32 `json:"species_index"`
	ActorID      string `json:"actor_id"`
	CaughtCount  uint32 `json:"caught_count"`
	BestReward   int64  `json:"best_reward"`
	ClaimedFirst bool   `json:"claimed_first"`
}

type TaskProgress struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Target      uint32 `json:"target"`
	Current     uint32 `json:"current"`
	RewardCoins int64  `json:"reward_coins"`
	RewardShard uint32 `json:"reward_shards"`
	Claimed     bool   `json:"claimed"`
}

type SignInDay struct {
	Day        int    `json:"day"` // 1..7
	Title      string `json:"title"`
	IconID     string `json:"icon_id"`
	Coins      int64  `json:"coins"`
	Shards     uint32 `json:"shards"`
	ItemID     string `json:"item_id,omitempty"`
	ItemCount  uint32 `json:"item_count,omitempty"`
	Claimed    bool   `json:"claimed"`
}

type EventNode struct {
	NodeID       int    `json:"node_id"` // 1..5
	Title        string `json:"title"`
	RequiredFish uint32 `json:"required_fish"`
	RewardCoins  int64  `json:"reward_coins"`
	RewardShards uint32 `json:"reward_shards"`
	RewardShells uint32 `json:"reward_shells"`
	Claimed      bool   `json:"claimed"`
}

type MailItem struct {
	MailID       uint64 `json:"mail_id"`
	Title        string `json:"title"`
	Body         string `json:"body"`
	SentAtSec    int64  `json:"sent_at_sec"`
	RewardCoins  int64  `json:"reward_coins"`
	RewardShards uint32 `json:"reward_shards"`
	RewardShells uint32 `json:"reward_shells"`
	ItemID       string `json:"item_id,omitempty"`
	ItemCount    uint32 `json:"item_count,omitempty"`
	Claimed      bool   `json:"claimed"`
}

type ShopItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	IconID      string `json:"icon_id"`
	Currency    string `json:"currency"` // "coins" | "jade" | "shells"
	Price       int64  `json:"price"`
	GrantItemID string `json:"grant_item_id"`
	GrantCount  uint32 `json:"grant_count"`
}

type FriendEntry struct {
	PlayerID      uint64 `json:"player_id"`
	DisplayName   string `json:"display_name"`
	PortraitIndex uint32 `json:"portrait_index"`
	Online        bool   `json:"online"`
	SeaZone       uint32 `json:"sea_zone"`
	RoomID        uint64 `json:"room_id"`
}

type RankEntry struct {
	Rank          int    `json:"rank"`
	PlayerID      uint64 `json:"player_id"`
	DisplayName   string `json:"display_name"`
	PortraitIndex uint32 `json:"portrait_index"`
	Score         int64  `json:"score"`
}

type BagItemEntry struct {
	ItemID string `json:"item_id"`
	Count  uint32 `json:"count"`
}

type EquippedCosmeticEntry struct {
	Slot       string `json:"slot"`
	CosmeticID string `json:"cosmetic_id"`
}

type Profile struct {
	PlayerID       uint64                        `json:"player_id"`
	DisplayName    string                        `json:"display_name"`
	PortraitIndex  uint32                        `json:"portrait_index"`
	Coins          int64                         `json:"coins"`
	Jade           int64                         `json:"jade"`
	Shards         uint32                        `json:"shards"`
	Shells         uint32                        `json:"shells"`
	EquippedCannon uint32                        `json:"equipped_cannon"`
	TotalCaught    uint32                        `json:"total_caught"`
	TotalShots     uint32                        `json:"total_shots"`
	BossKills      uint32                        `json:"boss_kills"`
	SkillCasts     uint32                        `json:"skill_casts"`
	BiggestCatch      int64                         `json:"biggest_catch"`
	SignInDaysDone         int                           `json:"signin_days_done"`
	ReliefDay              string                        `json:"relief_day,omitempty"`
	ReliefClaimsToday      int                           `json:"relief_claims_today"`
	ReliefWeekStartMs      uint64                        `json:"relief_week_start_ms,omitempty"`
	ReliefClaimsThisWeek   int                           `json:"relief_claims_this_week,omitempty"`
	WeeklyGoalWeekStartMs  uint64                        `json:"weekly_goal_week_start_ms,omitempty"`
	CodexMilestonesClaimed []int                         `json:"codex_milestones_claimed,omitempty"`
	Cannons           []CannonState                 `json:"cannons"`
	Bag            map[string]uint32             `json:"bag"`
	BagList        []BagItemEntry                `json:"bag_list"` // Unity JsonUtility-compatible flat array
	Encyclopedia   map[uint32]*EncyclopediaEntry `json:"encyclopedia"`
	EncyclopediaList []*EncyclopediaEntry        `json:"encyclopedia_list"` // Unity JsonUtility-compatible flat array
	DailyTasks     []TaskProgress                `json:"daily_tasks"`
	Achievements   []TaskProgress                `json:"achievements"`
	SignIn         []SignInDay                   `json:"signin"`
	EventNodes     []EventNode                   `json:"event_nodes"`
	Mails          []MailItem                    `json:"mails"`
	FriendIDs      []uint64                      `json:"friend_ids"`

	// Tiered Ethical Monetization & Never-Expiring Travel Pass (0 Pay-to-Win)
	OwnedCosmetics          []string                `json:"owned_cosmetics"`
	EquippedCosmetics       map[string]string       `json:"equipped_cosmetics"`
	EquippedCosmeticList    []EquippedCosmeticEntry `json:"equipped_cosmetic_list"` // Unity JsonUtility-compatible flat array
	Entitlements            map[string]bool         `json:"entitlements"`
	EntitlementList         []string                `json:"entitlement_list"` // Unity JsonUtility-compatible flat array
	TravelPassXP            uint32                  `json:"travel_pass_xp"`
	TravelPassFreeClaimed   []int                   `json:"travel_pass_free_claimed"`
	TravelPassDeluxeClaimed []int                   `json:"travel_pass_deluxe_claimed"`
	VoluntaryAdDay          string                  `json:"voluntary_ad_day,omitempty"`
	VoluntaryAdClaimsToday  int                     `json:"voluntary_ad_claims_today"`

	// V2 Ethical Monetization: 5-Book Never-Expiring Bookshelf, 1h Trials, Light Card (0 daily check-in),
	// Weekly Voluntary Ad Pool (35/week), Choice Box Quotas, Table Celebration Anti-AFK Weekly Cap, Gift Audit
	ActiveTravelPassID          string                `json:"active_travel_pass_id,omitempty"`
	TravelPassBookXP            map[string]uint32     `json:"travel_pass_book_xp,omitempty"`
	TravelPassBookFreeClaimed   map[string][]int      `json:"travel_pass_book_free_claimed,omitempty"`
	TravelPassBookDeluxeClaimed map[string][]int      `json:"travel_pass_book_deluxe_claimed,omitempty"`
	TravelPassBookDeluxeOwned   map[string]bool       `json:"travel_pass_book_deluxe_owned,omitempty"`
	TravelPassBookList          []TravelPassBookState `json:"travel_pass_book_list,omitempty"`

	CosmeticTrialUsed           []string              `json:"cosmetic_trial_used,omitempty"`
	ActiveCosmeticTrials        map[string]int64      `json:"active_cosmetic_trials,omitempty"`
	ActiveTrialList             []ActiveCosmeticTrial `json:"active_trial_list,omitempty"`

	LightCardExpiresAtMs        int64                 `json:"light_card_expires_at_ms,omitempty"`
	LightCardTrialWeekStartMs   uint64                `json:"light_card_trial_week_start_ms,omitempty"`
	LightCardTrialUsed          int                   `json:"light_card_trial_used,omitempty"`

	ChoiceBoxBought             map[string]int        `json:"choice_box_bought,omitempty"`

	VoluntaryAdWeekStartMs      uint64                `json:"voluntary_ad_week_start_ms,omitempty"`
	VoluntaryAdClaimsThisWeek   int                   `json:"voluntary_ad_claims_this_week,omitempty"`

	CelebrationRecvWeekStartMs  uint64                `json:"celebration_recv_week_start_ms,omitempty"`
	CelebrationRecvCoinsWeek    int64                 `json:"celebration_recv_coins_week,omitempty"`

	ReceivedGifts               []ReceivedGiftRecord  `json:"received_gifts,omitempty"`

	// Fair Multi-Round Tournament & Permanent Non-Demoting Career Tier
	TournamentPoints    uint32 `json:"tournament_points"`
	TournamentTier      int    `json:"tournament_tier"`
	TournamentTierName  string `json:"tournament_tier_name"`
	TournamentWins      uint32 `json:"tournament_wins"`
	TournamentPlayed    uint32 `json:"tournament_played"`
	BestTournamentRound uint32 `json:"best_tournament_round"`

	// Free single-slot 4-choose-1 Sea Seal (1..4, 0 Pay-to-Win)
	EquippedSeaSeal uint32 `json:"equipped_sea_seal"`

	// V6 Companion Pets, 1-Match Trials, Gift Chargeback Bitmap Hard-Gate & 45s Interactive Tutorial
	MatchTrialUsed         []string                `json:"match_trial_used,omitempty"`
	ActiveMatchTrials      map[string]string       `json:"active_match_trials,omitempty"`
	ActiveMatchTrialList   []EquippedCosmeticEntry `json:"active_match_trial_list,omitempty"` // Unity JsonUtility flat array
	LastExpiredMatchTrials []string                `json:"last_expired_match_trials,omitempty"`
	RevokedGiftBitmap      uint64                  `json:"revoked_gift_bitmap,omitempty"`
	RevokedGiftTargets     []string                `json:"revoked_gift_targets,omitempty"`
	TutorialCompleted      bool                    `json:"tutorial_completed"`
	TutorialSkipped        bool                    `json:"tutorial_skipped,omitempty"`
	TutorialStep           uint32                  `json:"tutorial_step"`
	PreferredTheme         string                  `json:"preferred_theme,omitempty"`
	PreferredOrientation   string                  `json:"preferred_orientation,omitempty"`
}

type OnlinePresence struct {
	Online  bool
	SeaZone uint32
	RoomID  uint64
}

type Store struct {
	mu         sync.Mutex
	savePath   string
	players    map[uint64]*Profile
	presence   map[uint64]OnlinePresence
	giftLog    map[string]GiftLedgerEntry
	orders     map[string]*PaymentOrderRecord
	nextMailID atomic.Uint64
	nextGiftID atomic.Uint64

	dirtyGen   uint64
	flushedGen uint64
	flushWake  chan struct{}
	stopCh     chan struct{}
	flushDone  chan struct{}
	closeOnce  sync.Once
}

var CannonNames = [6]string{"葫芦炮", "云纹炮", "莲华炮", "雷霆炮", "玄冰炮", "龙吟炮"}
var CannonUnlockCosts = [6]struct {
	Coins  int64
	Shards uint32
}{
	{0, 0},
	{2000, 10},
	{5000, 25},
	{12000, 50},
	{25000, 80},
	{50000, 120},
}

var ShopCatalog = []ShopItem{
	{ID: "shop_ice", Title: "冰封符×3", Description: "冻结全桌鱼群5秒", IconID: "icons/ice", Currency: "coins", Price: 1200, GrantItemID: "ice", GrantCount: 3},
	{ID: "shop_thunder", Title: "雷网符×3", Description: "连锁电击高倍鱼群", IconID: "icons/thunder", Currency: "coins", Price: 2400, GrantItemID: "thunder", GrantCount: 3},
	{ID: "shop_shards", Title: "灵玉碎片×20", Description: "解锁与升阶仙炮必备材料", IconID: "icons/jade-shard", Currency: "coins", Price: 3000, GrantItemID: "jade-shard", GrantCount: 20},
	{ID: "shop_key", Title: "龙宫秘钥×2", Description: "开启海宝灵箱", IconID: "icons/key", Currency: "shells", Price: 30, GrantItemID: "key", GrantCount: 2},
	{ID: "shop_chest", Title: "仙海宝箱×1", Description: "开启可得大量灵币与灵玉碎片", IconID: "icons/chest", Currency: "shells", Price: 20, GrantItemID: "chest", GrantCount: 1},
	{ID: "shop_skin", Title: "仙炮流光印×1", Description: "炮台进阶灵印（可兑换50灵玉碎片）", IconID: "icons/cannon-skin", Currency: "shells", Price: 60, GrantItemID: "cannon-skin", GrantCount: 1},
}

func NewStore(savePath string) *Store {
	s := &Store{
		savePath:  savePath,
		players:   make(map[uint64]*Profile),
		presence:  make(map[uint64]OnlinePresence),
		giftLog:   make(map[string]GiftLedgerEntry),
		orders:    make(map[string]*PaymentOrderRecord),
		flushWake: make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
		flushDone: make(chan struct{}),
	}
	s.nextMailID.Store(100)
	s.nextGiftID.Store(1000)
	if savePath != "" {
		s.loadFromDisk()
		go s.runDebouncedFlusher()
	} else {
		close(s.flushDone)
	}
	return s
}

func (s *Store) runDebouncedFlusher() {
	defer close(s.flushDone)
	ticker := time.NewTicker(350 * time.Millisecond)
	defer ticker.Stop()
	pending := false
	for {
		select {
		case <-s.stopCh:
			s.Flush()
			return
		case <-s.flushWake:
			pending = true
		case <-ticker.C:
			if pending {
				pending = false
				s.Flush()
			}
		}
	}
}

// Flush writes any pending dirty gameplay updates (shots/skills/captures) to disk.
func (s *Store) Flush() {
	if s.savePath == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dirtyGen > s.flushedGen {
		s.persistLocked()
	}
}

// Close stops the background persistence loop and flushes dirty state synchronously.
func (s *Store) Close() {
	s.closeOnce.Do(func() {
		close(s.stopCh)
		<-s.flushDone
	})
}

func (s *Store) markDirtyLocked() {
	if s.savePath == "" {
		return
	}
	s.dirtyGen++
	select {
	case s.flushWake <- struct{}{}:
	default:
	}
}

type persistedLedger struct {
	NextMailID uint64                         `json:"next_mail_id"`
	NextGiftID uint64                         `json:"next_gift_id"`
	Orders     map[string]*PaymentOrderRecord `json:"orders"`
	GiftLog    map[string]GiftLedgerEntry     `json:"gift_log"`
}

func ledgerPathFor(savePath string) string {
	if savePath == "" {
		return ""
	}
	if strings.HasSuffix(savePath, ".json") {
		return strings.TrimSuffix(savePath, ".json") + ".ledger.json"
	}
	return savePath + ".ledger.json"
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", path, time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	serr := f.Sync() // data must be on disk before the rename publishes it
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	// Never fall back to an in-place truncating write; on Windows a scanner briefly holding the file makes
	// the rename fail, so retry a few times and otherwise report the error (the caller keeps the data dirty).
	for attempt := 0; ; attempt++ {
		if err = os.Rename(tmp, path); err == nil {
			return nil
		}
		if attempt == 4 {
			_ = os.Remove(tmp)
			return err
		}
		time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
	}
}

// loadFromDisk refuses to start on an unreadable save instead of silently starting empty,
// which would overwrite every player on the next write.
func (s *Store) loadFromDisk() {
	if raw, err := os.ReadFile(s.savePath); err == nil {
		var loaded map[uint64]*Profile
		if err := json.Unmarshal(raw, &loaded); err != nil {
			panic(fmt.Sprintf("player save %s is corrupt (%v); restore it from backup before starting", s.savePath, err))
		}
		if loaded != nil {
			s.players = loaded
		}
	} else if !os.IsNotExist(err) {
		panic(fmt.Sprintf("cannot read player save %s: %v", s.savePath, err))
	}
	if lp := ledgerPathFor(s.savePath); lp != "" {
		if raw, err := os.ReadFile(lp); err == nil {
			var led persistedLedger
			if err := json.Unmarshal(raw, &led); err != nil {
				panic(fmt.Sprintf("payment ledger %s is corrupt (%v); restore it from backup before starting", lp, err))
			}
			{
				if led.Orders != nil {
					s.orders = led.Orders
				}
				if led.GiftLog != nil {
					s.giftLog = led.GiftLog
				}
				if led.NextMailID > s.nextMailID.Load() {
					s.nextMailID.Store(led.NextMailID)
				}
				if led.NextGiftID > s.nextGiftID.Load() {
					s.nextGiftID.Store(led.NextGiftID)
				}
			}
		}
	}
}

func (s *Store) persistLedgerLocked() error {
	lp := ledgerPathFor(s.savePath)
	if lp == "" {
		return nil
	}
	led := persistedLedger{
		NextMailID: s.nextMailID.Load(),
		NextGiftID: s.nextGiftID.Load(),
		Orders:     s.orders,
		GiftLog:    s.giftLog,
	}
	raw, err := json.MarshalIndent(led, "", "  ")
	if err == nil {
		err = writeFileAtomic(lp, raw)
	}
	if err != nil {
		log.Printf("persist payment ledger failed: %v", err)
	}
	return err
}

func (s *Store) persistLocked() {
	if s.savePath == "" {
		return
	}
	raw, err := json.MarshalIndent(s.players, "", "  ")
	if err == nil {
		err = writeFileAtomic(s.savePath, raw)
	}
	if err != nil {
		log.Printf("persist players failed (kept dirty for retry): %v", err)
	}
	if lerr := s.persistLedgerLocked(); err == nil && lerr == nil {
		s.flushedGen = s.dirtyGen
	} else {
		s.markDirtyLocked() // retried by the debounced flusher
	}
}

func (s *Store) newDefaultProfileLocked(playerID uint64, name string, portrait uint32) *Profile {
	if name == "" {
		name = fmt.Sprintf("渔仙%d", playerID%10000)
	}
	cannons := make([]CannonState, 6)
	for i := 0; i < 6; i++ {
		cannons[i] = CannonState{
			CannonID: uint32(i + 1),
			Name:     CannonNames[i],
			Unlocked: i == 0,
			Level:    1,
			PowerPct: uint32(i * 4),
		}
	}
	now := time.Now().Unix()
	p := &Profile{
		PlayerID:       playerID,
		DisplayName:    name,
		PortraitIndex:  portrait % 15, // 0..5 classic portraits + 6..14 nine Daoist Q-style classics heroes
		Coins:          20000,
		Jade:           200,
		Shards:         30,
		Shells:         25,
		EquippedCannon: 1,
		Cannons:        cannons,
		Bag: map[string]uint32{
			"ice":        5,
			"thunder":    3,
			"jade-shard": 30,
			"net":        5,
			"key":        2,
			"shell":      25,
			"chest":      2,
			"coin-pouch": 3,
			"pearl":      2,
		},
		Encyclopedia:          make(map[uint32]*EncyclopediaEntry),
		WeeklyGoalWeekStartMs: ResolveWeekStartMs(uint64(time.Now().UnixMilli())),
		DailyTasks:            defaultWeeklyLeisureGoals(),
		Achievements: []TaskProgress{
			{ID: "ach_catch_50", Title: "灵海渔徒", Description: "生涯累计捕获 50 条鱼", Target: 50, RewardCoins: 8000, RewardShard: 15},
			{ID: "ach_catch_300", Title: "四海仙渔", Description: "生涯累计捕获 300 条鱼", Target: 300, RewardCoins: 30000, RewardShard: 40},
			{ID: "ach_species_12", Title: "图鉴初成", Description: "解锁 12 种不同鱼类图鉴", Target: 12, RewardCoins: 12000, RewardShard: 25},
			{ID: "ach_boss_5", Title: "东海屠龙客", Description: "累计参与击杀 5 次海域 Boss", Target: 5, RewardCoins: 50000, RewardShard: 80},
		},
		SignIn: []SignInDay{
			{Day: 1, Title: "第1次登港·灵币礼", IconID: "icons/coin", Coins: 3000},
			{Day: 2, Title: "第2次登港·灵玉碎片", IconID: "icons/jade-shard", Shards: 15},
			{Day: 3, Title: "第3次登港·冰封仙符", IconID: "icons/ice", ItemID: "ice", ItemCount: 5},
			{Day: 4, Title: "第4次登港·金丝渔网", IconID: "icons/net", ItemID: "net", ItemCount: 5, Coins: 5000},
			{Day: 5, Title: "第5次登港·龙宫秘钥", IconID: "icons/key", ItemID: "key", ItemCount: 3},
			{Day: 6, Title: "第6次登港·东海灵珠", IconID: "icons/pearl", ItemID: "pearl", ItemCount: 3, Shards: 25},
			{Day: 7, Title: "第7次登港·仙海大宝箱", IconID: "icons/chest", ItemID: "chest", ItemCount: 2, Coins: 15000},
		},
		EventNodes: []EventNode{
			{NodeID: 1, Title: "蓬莱浅滩", RequiredFish: 5, RewardCoins: 3000, RewardShards: 8, RewardShells: 5},
			{NodeID: 2, Title: "珊瑚灵礁", RequiredFish: 20, RewardCoins: 6000, RewardShards: 15, RewardShells: 10},
			{NodeID: 3, Title: "归墟海眼", RequiredFish: 50, RewardCoins: 12000, RewardShards: 25, RewardShells: 15},
			{NodeID: 4, Title: "玄鲸海域", RequiredFish: 100, RewardCoins: 25000, RewardShards: 40, RewardShells: 25},
			{NodeID: 5, Title: "东海龙宫秘藏", RequiredFish: 200, RewardCoins: 60000, RewardShards: 80, RewardShells: 50},
		},
		Mails: []MailItem{
			{
				MailID: s.nextMailID.Add(1), Title: "欢迎来到《灵海仙渔》",
				Body: "道友初入仙港，特赠启动灵币与灵玉碎片，祝四海丰收、同桌斩龙！本游戏不肝不氪不打卡、游历通行证永不过期。",
				SentAtSec: now, RewardCoins: 5000, RewardShards: 15, ItemID: "ice", ItemCount: 3,
			},
		},
		OwnedCosmetics:              []string{},
		EquippedCosmetics:           make(map[string]string),
		Entitlements:                make(map[string]bool),
		TravelPassFreeClaimed:       []int{},
		TravelPassDeluxeClaimed:     []int{},
		ActiveTravelPassID:          DefaultTravelPassBookID,
		TravelPassBookXP:            make(map[string]uint32),
		TravelPassBookFreeClaimed:   make(map[string][]int),
		TravelPassBookDeluxeClaimed: make(map[string][]int),
		TravelPassBookDeluxeOwned:   make(map[string]bool),
		ActiveCosmeticTrials:        make(map[string]int64),
		ChoiceBoxBought:             make(map[string]int),
		TournamentTierName:          TournamentTierTable[0].Name,
		EquippedSeaSeal:             1,
	}
	ensureV6CompanionAndTutorialLocked(p)
	s.players[playerID] = p
	s.persistLocked()
	return p
}

func (s *Store) GetOrCreate(playerID uint64, name string, portrait uint32) Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		p = s.newDefaultProfileLocked(playerID, name, portrait)
	} else {
		ensureMonetizationFieldsLocked(p)
		ensureV6CompanionAndTutorialLocked(p)
		ensureTournamentProfileLocked(p)
		ensureRotationProfileLocked(p)
		ensureWeeklyGoalsLocked(p)
		if name != "" && p.DisplayName == "" {
			p.DisplayName = name
		}
	}
	return cloneProfile(p)
}

func (s *Store) Exists(playerID uint64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.players[playerID]
	return ok
}

func (s *Store) SetPresence(playerID uint64, online bool, seaZone uint32, roomID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.presence[playerID] = OnlinePresence{Online: online, SeaZone: seaZone, RoomID: roomID}
}

func (s *Store) GetCannonLevelAndPower(playerID uint64, cannonID uint32) (uint32, uint32) {
	lvl, power, _ := s.CannonStats(playerID, cannonID)
	return lvl, power
}

// CannonStats returns level/power for an unlocked cannon; locked or unknown cannons give base stats.
func (s *Store) CannonStats(playerID uint64, cannonID uint32) (uint32, uint32, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok || cannonID < 1 || int(cannonID) > len(p.Cannons) || !p.Cannons[cannonID-1].Unlocked {
		return 1, 0, false
	}
	c := p.Cannons[cannonID-1]
	return c.Level, c.PowerPct, true
}

// AddCoins applies a table win/loss delta to the wallet (never an absolute overwrite,
// so store-side purchases and rewards made while seated are preserved).
func (s *Store) AddCoins(playerID uint64, delta int64) {
	if delta == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.players[playerID]; ok {
		p.Coins += delta
		if p.Coins < 0 {
			p.Coins = 0
		}
		s.markDirtyLocked()
	}
}

func (s *Store) SyncCoins(playerID uint64, coins int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.players[playerID]; ok {
		p.Coins = coins
		s.persistLocked()
	}
}

func (s *Store) RecordShot(playerID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return
	}
	p.TotalShots++
	ensureWeeklyGoalsLocked(p)
	for i := range p.DailyTasks {
		if p.DailyTasks[i].ID == "daily_shots_20" && p.DailyTasks[i].Current < p.DailyTasks[i].Target {
			p.DailyTasks[i].Current++
		}
	}
	s.markDirtyLocked()
}

func (s *Store) RecordSkillCast(playerID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return
	}
	p.SkillCasts++
	ensureWeeklyGoalsLocked(p)
	for i := range p.DailyTasks {
		if p.DailyTasks[i].ID == "daily_skill_3" && p.DailyTasks[i].Current < p.DailyTasks[i].Target {
			p.DailyTasks[i].Current++
		}
	}
	s.markDirtyLocked()
}

func (s *Store) RecordCapture(playerID uint64, speciesIdx uint32, actorID string, rewardCoins int64, isBoss bool, shards, shells uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		p = s.newDefaultProfileLocked(playerID, "", 0)
	}
	p.TotalCaught++
	// Never-expiring Travel Pass Bookshelf XP grows organically from casual catches (0 FOMO, auto-rollover)
	xpGain := uint32(10)
	if isBoss {
		xpGain += 40
	}
	addTravelPassXPLocked(p, xpGain)
	if rewardCoins > p.BiggestCatch {
		p.BiggestCatch = rewardCoins
	}
	if shards > 0 {
		p.Shards += shards
		p.Bag["jade-shard"] += shards
	}
	if shells > 0 {
		p.Shells += shells
		p.Bag["shell"] += shells
	}
	if isBoss {
		p.BossKills++
		p.Bag["chest"]++
	}

	enc, exists := p.Encyclopedia[speciesIdx]
	if !exists {
		enc = &EncyclopediaEntry{SpeciesIndex: speciesIdx, ActorID: actorID}
		p.Encyclopedia[speciesIdx] = enc
	}
	enc.CaughtCount++
	if rewardCoins > enc.BestReward {
		enc.BestReward = rewardCoins
	}

	ensureWeeklyGoalsLocked(p)
	for i := range p.DailyTasks {
		t := &p.DailyTasks[i]
		switch t.ID {
		case "daily_catch_15":
			if t.Current < t.Target {
				t.Current++
			}
		case "daily_boss_1":
			if isBoss && t.Current < t.Target {
				t.Current++
			}
		}
	}
	speciesCount := uint32(len(p.Encyclopedia))
	for i := range p.Achievements {
		a := &p.Achievements[i]
		switch a.ID {
		case "ach_catch_50", "ach_catch_300":
			a.Current = p.TotalCaught
		case "ach_species_12":
			a.Current = speciesCount
		case "ach_boss_5":
			a.Current = p.BossKills
		}
	}
	s.markDirtyLocked()
}

func (s *Store) SendMail(playerID uint64, title, body string, coins int64, shards, shells uint32, itemID string, itemCount uint32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return
	}
	p.Mails = append([]MailItem{{
		MailID: s.nextMailID.Add(1), Title: title, Body: body, SentAtSec: time.Now().Unix(),
		RewardCoins: coins, RewardShards: shards, RewardShells: shells, ItemID: itemID, ItemCount: itemCount,
	}}, p.Mails...)
	s.persistLocked()
}

func (s *Store) UpdateProfile(playerID uint64, displayName string, portrait uint32) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	if displayName != "" {
		p.DisplayName = displayName
	}
	p.PortraitIndex = portrait % 15
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) UnlockCannon(playerID uint64, cannonID uint32) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	if cannonID < 1 || cannonID > 6 {
		return Profile{}, errors.New("invalid cannon_id")
	}
	c := &p.Cannons[cannonID-1]
	if c.Unlocked {
		p.EquippedCannon = cannonID
		s.persistLocked()
		return cloneProfile(p), nil
	}
	cost := CannonUnlockCosts[cannonID-1]
	if p.Coins < cost.Coins || p.Shards < cost.Shards {
		return Profile{}, fmt.Errorf("需要 %d 灵币 + %d 灵玉碎片", cost.Coins, cost.Shards)
	}
	p.Coins -= cost.Coins
	p.Shards -= cost.Shards
	if p.Bag["jade-shard"] >= cost.Shards {
		p.Bag["jade-shard"] -= cost.Shards
	}
	c.Unlocked = true
	p.EquippedCannon = cannonID
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) UpgradeCannon(playerID uint64, cannonID uint32) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	if cannonID < 1 || cannonID > 6 {
		return Profile{}, errors.New("invalid cannon_id")
	}
	c := &p.Cannons[cannonID-1]
	if !c.Unlocked {
		return Profile{}, errors.New("请先解锁该炮台")
	}
	if c.Level >= 10 {
		return Profile{}, errors.New("炮台已达最高阶")
	}
	coinCost := int64(c.Level) * 1500
	shardCost := c.Level * 8
	if p.Coins < coinCost || p.Shards < shardCost {
		return Profile{}, fmt.Errorf("升阶需要 %d 灵币 + %d 灵玉碎片", coinCost, shardCost)
	}
	p.Coins -= coinCost
	p.Shards -= shardCost
	if p.Bag["jade-shard"] >= shardCost {
		p.Bag["jade-shard"] -= shardCost
	}
	c.Level++
	c.PowerPct += 3
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) UseBagItem(playerID uint64, itemID string, count uint32) (Profile, string, error) {
	prof, msg, _, err := s.UseBagItemWithCoinDelta(playerID, itemID, count)
	return prof, msg, err
}

func (s *Store) UseBagItemWithCoinDelta(playerID uint64, itemID string, count uint32) (Profile, string, int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, "", 0, errors.New("player not found")
	}
	if count == 0 {
		count = 1
	}
	if p.Bag[itemID] < count {
		return Profile{}, "", 0, errors.New("背包道具数量不足")
	}
	var msg string
	var gainedCoins int64
	switch itemID {
	case "coin-pouch":
		gain := int64(count) * 2500
		p.Bag[itemID] -= count
		p.Coins += gain
		gainedCoins = gain
		msg = fmt.Sprintf("打开钱袋获得 +%d 灵币", gain)
	case "chest":
		gainCoins := int64(count) * 6000
		gainShards := count * 12
		p.Bag[itemID] -= count
		p.Coins += gainCoins
		gainedCoins = gainCoins
		p.Shards += gainShards
		p.Bag["jade-shard"] += gainShards
		msg = fmt.Sprintf("开启仙海宝箱获得 +%d 灵币、+%d 灵玉碎片", gainCoins, gainShards)
	case "pearl":
		gainJade := int64(count) * 25
		p.Bag[itemID] -= count
		p.Jade += gainJade
		msg = fmt.Sprintf("炼化灵珠获得 +%d 灵玉", gainJade)
	case "cannon-skin":
		gainShards := count * 50
		p.Bag[itemID] -= count
		p.Shards += gainShards
		p.Bag["jade-shard"] += gainShards
		msg = fmt.Sprintf("转化仙炮流光印获得 +%d 灵玉碎片", gainShards)
	case "key":
		gainCoins := int64(count) * 4500
		gainJade := int64(count) * 20
		gainShards := count * 10
		p.Bag[itemID] -= count
		p.Coins += gainCoins
		gainedCoins = gainCoins
		p.Jade += gainJade
		p.Shards += gainShards
		p.Bag["jade-shard"] += gainShards
		msg = fmt.Sprintf("开启龙宫秘藏获得 +%d 灵币、+%d 灵玉、+%d 灵玉碎片", gainCoins, gainJade, gainShards)
	default:
		return Profile{}, "", 0, errors.New("该道具在渔场或炮台升级时直接使用")
	}
	s.persistLocked()
	return cloneProfile(p), msg, gainedCoins, nil
}

// ConsumeBagItem deducts a consumable item (e.g. "ice", "thunder") when casting
// a fishing skill so players spend talismans from their bag before coins.
func (s *Store) ConsumeBagItem(playerID uint64, itemID string, count uint32) bool {
	if count == 0 || itemID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok || p.Bag[itemID] < count {
		return false
	}
	p.Bag[itemID] -= count
	s.persistLocked()
	return true
}

func (s *Store) BuyShopItem(playerID uint64, shopID string, count uint32) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	if count == 0 {
		count = 1
	}
	if count > 99 {
		count = 99 // keeps GrantCount*count far from uint32 overflow
	}
	var item *ShopItem
	for i := range ShopCatalog {
		if ShopCatalog[i].ID == shopID {
			item = &ShopCatalog[i]
			break
		}
	}
	if item == nil {
		return Profile{}, errors.New("商品不存在")
	}
	totalCost := item.Price * int64(count)
	switch item.Currency {
	case "coins":
		if p.Coins < totalCost {
			return Profile{}, errors.New("灵币不足")
		}
		p.Coins -= totalCost
	case "jade":
		if p.Jade < totalCost {
			return Profile{}, errors.New("灵玉不足")
		}
		p.Jade -= totalCost
	case "shells":
		if int64(p.Shells) < totalCost {
			return Profile{}, errors.New("灵贝不足")
		}
		p.Shells -= uint32(totalCost)
		if p.Bag["shell"] >= uint32(totalCost) {
			p.Bag["shell"] -= uint32(totalCost)
		}
	}
	grant := item.GrantCount * count
	p.Bag[item.GrantItemID] += grant
	if item.GrantItemID == "jade-shard" {
		p.Shards += grant
	}
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) ClaimEncyclopediaFirst(playerID uint64, speciesIdx uint32) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	enc, exists := p.Encyclopedia[speciesIdx]
	if !exists || enc.CaughtCount == 0 {
		return Profile{}, errors.New("尚未捕获该鱼种")
	}
	if enc.ClaimedFirst {
		return Profile{}, errors.New("已领取首次图鉴奖励")
	}
	enc.ClaimedFirst = true
	p.Jade += 15
	p.Coins += 1500
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) ClaimTaskOrAchievement(playerID uint64, id string, isAchievement bool) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	list := p.DailyTasks
	if isAchievement {
		list = p.Achievements
	}
	for i := range list {
		if list[i].ID == id {
			if list[i].Claimed {
				return Profile{}, errors.New("奖励已领取")
			}
			if list[i].Current < list[i].Target {
				return Profile{}, errors.New("进度尚未达成")
			}
			list[i].Claimed = true
			p.Coins += list[i].RewardCoins
			p.Shards += list[i].RewardShard
			p.Bag["jade-shard"] += list[i].RewardShard
			s.persistLocked()
			return cloneProfile(p), nil
		}
	}
	return Profile{}, errors.New("未找到对应任务/成就")
}

func (s *Store) ClaimSignIn(playerID uint64, day int) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	if day < 1 || day > len(p.SignIn) {
		return Profile{}, errors.New("无效签到天数")
	}
	d := &p.SignIn[day-1]
	if d.Claimed {
		return Profile{}, errors.New("该日已签到")
	}
	if day > p.SignInDaysDone+1 {
		return Profile{}, errors.New("请按顺序领取前一日签到")
	}
	d.Claimed = true
	p.SignInDaysDone = day
	p.Coins += d.Coins
	if d.Shards > 0 {
		p.Shards += d.Shards
		p.Bag["jade-shard"] += d.Shards
	}
	if d.ItemID != "" && d.ItemCount > 0 {
		p.Bag[d.ItemID] += d.ItemCount
	}
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) ClaimEventNode(playerID uint64, nodeID int) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	for i := range p.EventNodes {
		n := &p.EventNodes[i]
		if n.NodeID == nodeID {
			if n.Claimed {
				return Profile{}, errors.New("该海岛节点已领取")
			}
			if p.TotalCaught < n.RequiredFish {
				return Profile{}, fmt.Errorf("需要累计捕鱼 %d 条", n.RequiredFish)
			}
			n.Claimed = true
			p.Coins += n.RewardCoins
			p.Shards += n.RewardShards
			p.Bag["jade-shard"] += n.RewardShards
			p.Shells += n.RewardShells
			p.Bag["shell"] += n.RewardShells
			s.persistLocked()
			return cloneProfile(p), nil
		}
	}
	return Profile{}, errors.New("节点不存在")
}

func (s *Store) ClaimMail(playerID uint64, mailID uint64) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return Profile{}, errors.New("player not found")
	}
	claimedAny := false
	for i := range p.Mails {
		m := &p.Mails[i]
		if (mailID == 0 || m.MailID == mailID) && !m.Claimed {
			m.Claimed = true
			p.Coins += m.RewardCoins
			p.Shards += m.RewardShards
			p.Bag["jade-shard"] += m.RewardShards
			p.Shells += m.RewardShells
			p.Bag["shell"] += m.RewardShells
			if m.ItemID != "" && m.ItemCount > 0 {
				p.Bag[m.ItemID] += m.ItemCount
			}
			claimedAny = true
		}
	}
	if !claimedAny {
		return Profile{}, errors.New("没有可领取的邮件附件")
	}
	s.persistLocked()
	return cloneProfile(p), nil
}

func (s *Store) AddFriend(playerID, friendID uint64) ([]FriendEntry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if playerID == friendID || friendID == 0 {
		return nil, errors.New("无效好友 ID")
	}
	p, ok := s.players[playerID]
	if !ok {
		return nil, errors.New("player not found")
	}
	if _, exists := s.players[friendID]; !exists {
		s.newDefaultProfileLocked(friendID, fmt.Sprintf("仙友%d", friendID%10000), uint32(friendID%6))
	}
	already := false
	for _, id := range p.FriendIDs {
		if id == friendID {
			already = true
			break
		}
	}
	if !already {
		p.FriendIDs = append(p.FriendIDs, friendID)
		s.persistLocked()
	}
	return s.listFriendsLocked(p), nil
}

func (s *Store) ListFriends(playerID uint64) []FriendEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		return nil
	}
	return s.listFriendsLocked(p)
}

func (s *Store) listFriendsLocked(p *Profile) []FriendEntry {
	out := make([]FriendEntry, 0, len(p.FriendIDs))
	for _, fid := range p.FriendIDs {
		fp, ok := s.players[fid]
		if !ok {
			continue
		}
		pr := s.presence[fid]
		out = append(out, FriendEntry{
			PlayerID:      fp.PlayerID,
			DisplayName:   fp.DisplayName,
			PortraitIndex: fp.PortraitIndex,
			Online:        pr.Online,
			SeaZone:       pr.SeaZone,
			RoomID:        pr.RoomID,
		})
	}
	return out
}

func (s *Store) Ranking(tab string, limit int) []RankEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if limit <= 0 {
		limit = 20
	}
	list := make([]RankEntry, 0, len(s.players))
	for _, p := range s.players {
		var score int64
		switch tab {
		case "captures":
			score = int64(p.TotalCaught)
		case "biggest":
			score = p.BiggestCatch
		case "tournament":
			score = int64(p.TournamentPoints)
		default:
			score = p.Coins
		}
		list = append(list, RankEntry{
			PlayerID:      p.PlayerID,
			DisplayName:   p.DisplayName,
			PortraitIndex: p.PortraitIndex,
			Score:         score,
		})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Score != list[j].Score {
			return list[i].Score > list[j].Score
		}
		return list[i].PlayerID < list[j].PlayerID
	})
	if len(list) > limit {
		list = list[:limit]
	}
	for i := range list {
		list[i].Rank = i + 1
	}
	return list
}

const (
	DailyReliefLimit      = 3  // Legacy constant kept for compatibility
	WeeklyReliefLimit     = 21 // Anti-chore weekly safety pool (UTC+8 Monday 05:00 reset, 0 daily chore wording)
	DailyReliefGrantCoins = int64(3000)
	ReliefThresholdCoins  = int64(500)
)

func defaultWeeklyLeisureGoals() []TaskProgress {
	return []TaskProgress{
		{ID: "daily_shots_20", Title: "本周轻松试炮", Description: "随进随玩：本周任意海域发射 20 发灵弹（周一 05:00 刷新，绝不逼每日打卡）", Target: 20, RewardCoins: 2000, RewardShard: 5},
		{ID: "daily_catch_15", Title: "本周渔获满舱", Description: "休闲游历：本周累计捕获 15 条灵鱼（随打随领）", Target: 15, RewardCoins: 3500, RewardShard: 10},
		{ID: "daily_skill_3", Title: "本周仙法助兴", Description: "随手体验：本周释放 3 次捕鱼仙法技能", Target: 3, RewardCoins: 2500, RewardShard: 8},
		{ID: "daily_boss_1", Title: "本周同桌共斗", Description: "好友同乐：本周参与击杀 1 次海域 Boss", Target: 1, RewardCoins: 10000, RewardShard: 25},
	}
}

func ensureWeeklyGoalsLocked(p *Profile) {
	wk := ResolveWeekStartMs(uint64(time.Now().UnixMilli()))
	if p.WeeklyGoalWeekStartMs != wk || len(p.DailyTasks) == 0 {
		p.WeeklyGoalWeekStartMs = wk
		p.DailyTasks = defaultWeeklyLeisureGoals()
	}
}

// ClaimDailyRelief grants free subsidy coins (up to 21x/week pooled, zero daily chore wording) when coins drop below 500.
func (s *Store) ClaimDailyRelief(playerID uint64) (Profile, int64, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.players[playerID]
	if !ok {
		p = s.newDefaultProfileLocked(playerID, "", 0)
		s.players[playerID] = p
	}
	wk := ResolveWeekStartMs(uint64(time.Now().UnixMilli()))
	if p.ReliefWeekStartMs != wk {
		p.ReliefWeekStartMs = wk
		p.ReliefClaimsThisWeek = 0
		p.ReliefClaimsToday = 0
	}
	if p.Coins >= ReliefThresholdCoins {
		return cloneProfile(p), 0, WeeklyReliefLimit - p.ReliefClaimsThisWeek, fmt.Errorf("当前灵币充足（≥%d），无需领取灵泉救济金", ReliefThresholdCoins)
	}
	if p.ReliefClaimsThisWeek >= WeeklyReliefLimit {
		return cloneProfile(p), 0, 0, fmt.Errorf("本周 %d 次免费灵泉救济已领完，周一 05:00 自动刷新或可打开背包使用钱袋", WeeklyReliefLimit)
	}
	p.ReliefClaimsThisWeek++
	p.ReliefClaimsToday = p.ReliefClaimsThisWeek
	p.Coins += DailyReliefGrantCoins
	s.persistLocked()
	return cloneProfile(p), DailyReliefGrantCoins, WeeklyReliefLimit - p.ReliefClaimsThisWeek, nil
}

func cloneProfile(p *Profile) Profile {
	raw, _ := json.Marshal(p)
	var cp Profile
	_ = json.Unmarshal(raw, &cp)

	// Populate deterministic flat arrays for Unity JsonUtility compatibility
	cp.BagList = make([]BagItemEntry, 0, len(cp.Bag))
	for k, v := range cp.Bag {
		cp.BagList = append(cp.BagList, BagItemEntry{ItemID: k, Count: v})
	}
	sort.Slice(cp.BagList, func(i, j int) bool { return cp.BagList[i].ItemID < cp.BagList[j].ItemID })

	cp.EncyclopediaList = make([]*EncyclopediaEntry, 0, len(cp.Encyclopedia))
	for _, entry := range cp.Encyclopedia {
		if entry != nil {
			cp.EncyclopediaList = append(cp.EncyclopediaList, entry)
		}
	}
	sort.Slice(cp.EncyclopediaList, func(i, j int) bool { return cp.EncyclopediaList[i].SpeciesIndex < cp.EncyclopediaList[j].SpeciesIndex })

	cp.EquippedCosmeticList = make([]EquippedCosmeticEntry, 0, len(cp.EquippedCosmetics))
	for slot, cid := range cp.EquippedCosmetics {
		cp.EquippedCosmeticList = append(cp.EquippedCosmeticList, EquippedCosmeticEntry{Slot: slot, CosmeticID: cid})
	}
	sort.Slice(cp.EquippedCosmeticList, func(i, j int) bool { return cp.EquippedCosmeticList[i].Slot < cp.EquippedCosmeticList[j].Slot })

	cp.EntitlementList = make([]string, 0, len(cp.Entitlements))
	for eid, owned := range cp.Entitlements {
		if owned {
			cp.EntitlementList = append(cp.EntitlementList, eid)
		}
	}
	sort.Strings(cp.EntitlementList)

	cp.TravelPassBookList = buildTravelPassBookStates(&cp)
	nowMs := time.Now().UnixMilli()
	cp.ActiveTrialList = make([]ActiveCosmeticTrial, 0, len(cp.ActiveCosmeticTrials))
	for cid, exp := range cp.ActiveCosmeticTrials {
		if exp > nowMs {
			slot := ""
			if c := findCosmetic(cid); c != nil {
				slot = c.Slot
			}
			cp.ActiveTrialList = append(cp.ActiveTrialList, ActiveCosmeticTrial{
				CosmeticID:  cid,
				Slot:        slot,
				ExpiresAtMs: exp,
			})
		}
	}
	sort.Slice(cp.ActiveTrialList, func(i, j int) bool { return cp.ActiveTrialList[i].CosmeticID < cp.ActiveTrialList[j].CosmeticID })

	cp.ActiveMatchTrialList = make([]EquippedCosmeticEntry, 0, len(cp.ActiveMatchTrials))
	for slot, cid := range cp.ActiveMatchTrials {
		cp.ActiveMatchTrialList = append(cp.ActiveMatchTrialList, EquippedCosmeticEntry{Slot: slot, CosmeticID: cid})
	}
	sort.Slice(cp.ActiveMatchTrialList, func(i, j int) bool { return cp.ActiveMatchTrialList[i].Slot < cp.ActiveMatchTrialList[j].Slot })
	return cp
}
