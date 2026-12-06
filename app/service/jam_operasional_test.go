package service

import (
	"testing"
	"time"

	"github.com/GodzGit/Antri.in/helper"
)

func TestDalamJamOperasional(t *testing.T) {
	jam := func(h, m int) time.Time {
		return time.Date(2026, 12, 6, h, m, 0, 0, helper.WIB)
	}

	cases := []struct {
		nama string
		now  time.Time
		mau  bool
	}{
		{"sebelum buka", jam(7, 59), false},
		{"tepat jam buka", jam(8, 0), true},
		{"di tengah jam", jam(12, 0), true},
		{"tepat jam tutup", jam(16, 0), false},
		{"setelah tutup", jam(16, 1), false},
	}

	for _, c := range cases {
		if got := dalamJamOperasional(c.now, "08:00", "16:00"); got != c.mau {
			t.Errorf("%s: dapat %v, mau %v", c.nama, got, c.mau)
		}
	}
}

func TestDalamJamOperasional_KonversiWIB(t *testing.T) {
	// 01:30 UTC = 08:30 WIB, harus dianggap buka.
	utc := time.Date(2026, 12, 6, 1, 30, 0, 0, time.UTC)
	if !dalamJamOperasional(utc, "08:00", "16:00") {
		t.Error("waktu UTC harus dikonversi ke WIB dulu")
	}
}
