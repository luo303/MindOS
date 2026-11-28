package memory

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

const profileFacetLimit = 3

// ProfileLine 是一条可追到原记忆的短画像陈述。
type ProfileLine struct {
	ID   int64  `json:"id"`
	Text string `json:"text"`
}

// Profile 只派生稳定信息，不保存第二套可能过期的事实。
type Profile struct {
	Facts    []ProfileLine `json:"facts"`
	Behavior []ProfileLine `json:"behavior"`
}

func summarizeProfile(items []Memory) Profile {
	profile := Profile{Facts: []ProfileLine{}, Behavior: []ProfileLine{}}
	for _, item := range items {
		if item.Status != active || item.Scope != "" || item.ExpiresAt != nil {
			continue
		}
		var facet *[]ProfileLine
		switch item.Category {
		case "profile":
			facet = &profile.Facts
		case "preference", "habit", "rule":
			facet = &profile.Behavior
		default:
			continue
		}
		value := strings.Join(strings.Fields(item.Value), " ")
		if legacy := preferenceContext([]Memory{item}); legacy != "" {
			_, value, _ = strings.Cut(legacy, "\n- ")
		}
		if len(*facet) < profileFacetLimit && value != "" && safeContent(value) {
			if len([]rune(value)) > 100 {
				value = clipped(value, 99) + "…"
			}
			*facet = append(*facet, ProfileLine{ID: item.ID, Text: value})
		}
	}
	return profile
}

// Profile 返回稳定、全局且生效的记忆；临时和项目条目仍可在记忆库查看。
func (service *Service) Profile(ctx context.Context, ownerID int64) (Profile, error) {
	var items []Memory
	base := service.repo.db.WithContext(ctx).Select(memoryColumns).
		Where("owner_id = ? AND status = 'active' AND scope = '' AND expires_at IS NULL", ownerID).
		Order("pinned DESC, updated_at DESC, id DESC").Limit(profileFacetLimit).Session(&gorm.Session{})
	for _, categories := range [][]string{{"profile"}, {"preference", "habit", "rule"}} {
		var rows []Memory
		if err := base.Where("category IN ?", categories).Find(&rows).Error; err != nil {
			return Profile{}, err
		}
		items = append(items, rows...)
	}
	return summarizeProfile(items), nil
}
