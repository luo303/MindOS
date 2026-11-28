package memory

import (
	"strings"
	"testing"
	"time"
)

func TestProfileIsStableAndBounded(t *testing.T) {
	expiry := time.Now().Add(time.Hour)
	items := []Memory{
		{ID: 1, Value: "使用 Go", Status: active, Metadata: Metadata{Category: "profile"}},
		{ID: 2, Value: "喜欢短回答", Status: active, Metadata: Metadata{Category: "preference"}},
		{ID: 3, Value: "临时更喜欢 Rust", Status: active, Metadata: Metadata{Category: "habit", ExpiresAt: &expiry}},
		{ID: 4, Value: "项目详细进度", Status: active, Metadata: Metadata{Category: "project"}},
		{ID: 5, Value: "归档内容", Status: archived, Metadata: Metadata{Category: "profile"}},
		{ID: 6, Value: "项目专用偏好", Status: active, Metadata: Metadata{Category: "rule", Scope: "MindOS"}},
		{ID: 7, Value: strings.Repeat("长", 500), Status: active, Metadata: Metadata{Category: "habit"}},
	}
	profile := summarizeProfile(items)
	if len(profile.Facts) != 1 || len(profile.Behavior) != 2 || len([]rune(profile.Behavior[1].Text)) > 100 {
		t.Fatalf("unexpected profile: %+v", profile)
	}
}
