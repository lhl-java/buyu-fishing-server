package room

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"buyu_fishing/internal/storage"
)

// Keep immutable player-created WK/PK records separate from live RM seats and
// built-in templates. The first random character selects one of 32 snapshots.
type sharePartition struct {
	Schema    int                    `json:"schema"`
	Templates []*PveWorkshopTemplate `json:"templates"`
	Duels     []*SeedDuelRecord      `json:"duels"`
}

type shareArchive struct {
	db     storage.Backend
	prefix string
	parts  map[byte]sharePartition
}

func validShareCode(code, prefix string, partition byte) bool {
	if len(code) != 6 || !strings.HasPrefix(code, prefix) || code[2] != partition {
		return false
	}
	for _, c := range code[2:] {
		if !strings.ContainsRune(shareCodeAlphabet, c) {
			return false
		}
	}
	return true
}

// OpenShareArchive is called before opening listeners. A damaged snapshot must
// not be replaced by an empty registry on the next successful save.
func (m *Manager) OpenShareArchive(savePath string) error {
	if savePath == "" {
		return nil
	}
	m.shareWriter.Lock()
	defer m.shareWriter.Unlock()
	if m.archive != nil {
		return nil
	}
	archive := &shareArchive{
		db: storage.NewFromEnv(filepath.Dir(savePath)), prefix: filepath.Base(savePath) + ".shares-",
		parts: make(map[byte]sharePartition),
	}
	templates := make(map[string]*PveWorkshopTemplate)
	for _, tpl := range defaultCuratedWorkshopTemplates() {
		templates[tpl.Code] = tpl
	}
	duels := make(map[string]*SeedDuelRecord)
	for i := 0; i < len(shareCodeAlphabet); i++ {
		key := shareCodeAlphabet[i]
		data, exists, err := archive.db.LoadSnapshot(archive.prefix + string(key))
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		var part sharePartition
		if err := json.Unmarshal(data, &part); err != nil || part.Schema != 1 {
			return fmt.Errorf("invalid share archive partition %c", key)
		}
		for _, tpl := range part.Templates {
			if tpl == nil || !validShareCode(tpl.Code, "WK", key) || templates[tpl.Code] != nil ||
				tpl.CreatorID == 0 || SanitizeWorkshopTemplate(*tpl) != *tpl {
				return fmt.Errorf("invalid workshop record in partition %c", key)
			}
			templates[tpl.Code] = tpl
		}
		for _, d := range part.Duels {
			if d == nil || !validShareCode(d.DuelCode, "PK", key) || duels[d.DuelCode] != nil ||
				d.SeaZone < 1 || d.SeaZone > 4 || d.ChallengerID == 0 || d.TargetScore < 0 ||
				(d.Mode != "blitz_90s" && d.Mode != "standard") {
				return fmt.Errorf("invalid duel record in partition %c", key)
			}
			duels[d.DuelCode] = d
		}
		archive.parts[key] = part
	}
	m.mu.Lock()
	m.archive, m.workshopTemplates, m.seedDuels = archive, templates, duels
	m.mu.Unlock()
	return nil
}

// Only share writers serialize. Disk I/O never holds the room manager or a
// battle tick lock. Readers see a code only after its snapshot was accepted.
func (m *Manager) issueShare(prefix, seed string, tpl *PveWorkshopTemplate, duel *SeedDuelRecord) (string, error) {
	m.shareWriter.Lock()
	defer m.shareWriter.Unlock()
	for salt := 0; salt < 64; salt++ {
		code := makeShareCode(prefix, []byte(fmt.Sprintf("%s:%d", seed, salt)))
		m.mu.Lock()
		m.initSignatureRegistriesLocked()
		taken := m.workshopTemplates[code] != nil || m.seedDuels[code] != nil
		m.mu.Unlock()
		if taken {
			continue
		}
		if tpl != nil {
			tpl.Code = code
		} else {
			duel.DuelCode = code
		}
		if a := m.archive; a != nil {
			key := code[2]
			part := a.parts[key]
			part.Schema = 1
			if tpl != nil {
				part.Templates = append(part.Templates, tpl)
			} else {
				part.Duels = append(part.Duels, duel)
			}
			data, err := json.Marshal(part)
			if err != nil || a.db.SaveSnapshot(a.prefix+string(key), data) != nil {
				return "", errors.New("分享码保存失败，请稍后重试")
			}
			a.parts[key] = part
		}
		m.mu.Lock()
		if tpl != nil {
			m.workshopTemplates[code] = tpl
		} else {
			m.seedDuels[code] = duel
		}
		m.mu.Unlock()
		return code, nil
	}
	return "", errors.New("could not allocate unique share code")
}
