package memory

import (
	"sort"
	"strings"
	"time"
	"unicode"
)

func usable(item Memory, now time.Time) bool {
	return item.Status == active && (item.ExpiresAt == nil || item.ExpiresAt.After(now))
}

// searchTerms 同时覆盖英文单词和中文相邻字；不按空格切中文句子。
func searchTerms(text string) map[string]struct{} {
	terms := make(map[string]struct{})
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		var run []rune
		flush := func() {
			if len(run) > 1 {
				terms[string(run)] = struct{}{}
			}
			run = nil
		}
		var prev rune
		for _, char := range word {
			if unicode.Is(unicode.Han, char) {
				flush()
				if prev != 0 {
					terms[string([]rune{prev, char})] = struct{}{}
				}
				prev = char
			} else {
				prev = 0
				run = append(run, char)
			}
		}
		flush()
	}
	return terms
}

func relatedMemories(items []Memory, question string, now time.Time, limit int) []Memory {
	terms := searchTerms(question)
	type scored struct {
		item  Memory
		score int
	}
	var ranked []scored
	for _, item := range items {
		if !usable(item, now) {
			continue
		}
		if item.Scope != "" && !strings.Contains(normalize(question), normalize(item.Scope)) {
			continue
		}
		score := 0
		for term := range searchTerms(item.Value + " " + item.Scope) {
			if _, ok := terms[term]; ok {
				score++
			}
		}
		if item.Pinned || aliases(item.Key, item.Value) != nil {
			score += 10000
		} else if item.Scope == "" && (item.Category == "preference" || item.Category == "rule") {
			// 全局协作偏好不要求问题里重复出现原文；仍与相关条目共享上限。
			score++
		}
		if score > 0 {
			ranked = append(ranked, scored{item, score})
		}
	}
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
	result := make([]Memory, 0, limit)
	for _, row := range ranked {
		if len(result) == limit {
			break
		}
		result = append(result, row.item)
	}
	return result
}
