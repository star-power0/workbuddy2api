package scheduler

import (
	"testing"
	"time"
)

// TestJitterAfterBounded 抖动只往后推、且不超过上限：
// 往后推才能保证不会落回上一个整点造成同一档重复触发。
func TestJitterAfterBounded(t *testing.T) {
	base := time.Date(2026, 10, 21, 9, 0, 0, 0, time.Local)

	if got := jitterAfter(base, 0); !got.Equal(base) {
		t.Errorf("jitter=0 应准点，得到 %v", got)
	}
	if got := jitterAfter(base, -5); !got.Equal(base) {
		t.Errorf("负值应按关闭处理，得到 %v", got)
	}

	const maxMin = 15
	limit := base.Add(maxMin * time.Minute)
	offset := false
	for i := 0; i < 500; i++ {
		got := jitterAfter(base, maxMin)
		if got.Before(base) {
			t.Fatalf("抖动不能早于整点：%v", got)
		}
		if got.After(limit) {
			t.Fatalf("抖动超上限：%v > %v", got, limit)
		}
		if !got.Equal(base) {
			offset = true
		}
	}
	if !offset {
		t.Error("500 次采样全部落在整点，抖动没生效")
	}
	// 抖动后仍应落在同一个小时内（Run 依赖 Hour() 判定触发档位）。
	if h := jitterAfter(base, maxMin).Hour(); h != 9 {
		t.Errorf("抖动跨出了整点小时：hour=%d", h)
	}
}
