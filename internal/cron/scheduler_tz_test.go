package cron

// 本文件为新增回归测试，覆盖 cron 表达式按指定时区解析以及时区回退逻辑。

import (
	"testing"
	"time"
)

// 新增回归测试：验证 "0 9 * * *" 在 Asia/Shanghai 时区下于北京时间 09:00 触发，
// 而非 UTC 09:00 或服务器默认时区。
// "0 9 * * *" stored with Asia/Shanghai must fire at 09:00 Beijing time
// (01:00 UTC), not at 09:00 server/UTC time — the original bug where a
// 东八区 chatter's "每天早上 9 点" reminder arrived at 下午 5 点.
func TestNextOccurrenceInHonorsLocation(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	// 2026-06-05 00:00 UTC = 08:00 Beijing — next "0 9 * * *" in
	// Shanghai is 09:00 Beijing = 01:00 UTC the same day.
	after := time.Date(2026, 6, 5, 0, 0, 0, 0, time.UTC)

	got := NextOccurrenceIn("0 9 * * *", after, sh)
	want := time.Date(2026, 6, 5, 9, 0, 0, 0, sh)
	if !got.Equal(want) {
		t.Errorf("Shanghai: got %v, want %v", got, want)
	}

	// Same instant evaluated in UTC lands 8 hours later on the wall.
	gotUTC := NextOccurrenceIn("0 9 * * *", after, time.UTC)
	wantUTC := time.Date(2026, 6, 5, 9, 0, 0, 0, time.UTC)
	if !gotUTC.Equal(wantUTC) {
		t.Errorf("UTC: got %v, want %v", gotUTC, wantUTC)
	}
	if gotUTC.Sub(got) != 8*time.Hour {
		t.Errorf("expected 8h gap between UTC and Shanghai fire, got %v", gotUTC.Sub(got))
	}
}

// 新增回归测试：验证 loc 为 nil 时安全回退到服务器本地时区。
func TestNextOccurrenceInNilLocation(t *testing.T) {
	after := time.Date(2026, 6, 5, 0, 30, 0, 0, time.UTC)
	got := NextOccurrenceIn("*/5 * * * *", after, nil)
	if !got.After(after) {
		t.Errorf("expected occurrence after %v, got %v", after, got)
	}
}

// 新增回归测试：验证 LocationOf 对空值、UTC、合法 IANA 时区及非法时区的回退处理。
func TestLocationOf(t *testing.T) {
	if loc := LocationOf(""); loc != time.Local {
		t.Errorf("empty name: want time.Local, got %v", loc)
	}
	// Legacy rows were hardcoded "UTC" — they must keep UTC semantics.
	if loc := LocationOf("UTC"); loc != time.UTC {
		t.Errorf("UTC: want time.UTC, got %v", loc)
	}
	if loc := LocationOf("Asia/Shanghai"); loc.String() != "Asia/Shanghai" {
		t.Errorf("Asia/Shanghai: got %v", loc)
	}
	if loc := LocationOf("Not/AZone"); loc != time.Local {
		t.Errorf("unknown name: want time.Local fallback, got %v", loc)
	}
}

// 新增回归测试：覆盖原 bug 场景——东八区用户设置的每天 10:15 提醒，
// 必须在北京时间 10:15 触发，而不是 UTC 10:15（对应北京时间 18:15）。
// Regression: a daily 10:15 job in Asia/Shanghai must fire at 10:15
// Beijing time, not 10:15 UTC (which would be 18:15 Beijing).
func TestNextOccurrenceIn_Daily1015Shanghai(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	// 10:30 Beijing = 02:30 UTC. Next "15 10 * * *" in Shanghai is
	// 10:15 Beijing the following day = 02:15 UTC.
	after := time.Date(2026, 6, 25, 10, 30, 0, 0, sh)
	got := NextOccurrenceIn("15 10 * * *", after, sh)
	want := time.Date(2026, 6, 26, 10, 15, 0, 0, sh)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// 新增回归测试：验证 cron 表达式支持 weekday 范围（如 1-5 表示工作日）。
func TestNextOccurrenceIn_WeekdayRange(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	// 2026-06-26 是周五，14:00 Beijing。下一个 "15 13 * * 1-5" 是下周一 13:15。
	after := time.Date(2026, 6, 26, 14, 0, 0, 0, sh)
	got := NextOccurrenceIn("15 13 * * 1-5", after, sh)
	want := time.Date(2026, 6, 29, 13, 15, 0, 0, sh)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// Monthly schedules can be several weeks away; they must not fall back to
// an arbitrary near-future time.
func TestNextOccurrenceIn_MonthlyBoundary(t *testing.T) {
	sh, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatalf("load Asia/Shanghai: %v", err)
	}
	after := time.Date(2026, 6, 2, 10, 0, 0, 0, sh)
	got := NextOccurrenceIn("0 9 1 * *", after, sh)
	want := time.Date(2026, 7, 1, 9, 0, 0, 0, sh)
	if !got.Equal(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// 新增回归测试：验证 cron 表达式支持列表（如 1,3,5）。
func TestFieldMatch_ListAndRange(t *testing.T) {
	if !fieldMatch("1,3,5", 3) {
		t.Errorf("list: 3 should match 1,3,5")
	}
	if fieldMatch("1,3,5", 4) {
		t.Errorf("list: 4 should not match 1,3,5")
	}
	if !fieldMatch("1-5", 4) {
		t.Errorf("range: 4 should match 1-5")
	}
	if fieldMatch("1-5", 6) {
		t.Errorf("range: 6 should not match 1-5")
	}
	if !fieldMatch("1-10/2", 7) {
		t.Errorf("range/step: 7 should match 1-10/2")
	}
	if fieldMatch("1-10/2", 8) {
		t.Errorf("range/step: 8 should not match 1-10/2")
	}
}
