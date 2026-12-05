package helper

import (
	"testing"
	"time"
)

func TestWaktuDiWIB(t *testing.T) {
	// Skenario: 13 November 2026, pukul 23.30 UTC.
	// Dalam WIB (UTC+7), ini sudah masuk tanggal 14 November 2026 pukul 06.30 pagi.
	nowUTC := time.Date(2026, time.November, 13, 23, 30, 0, 0, time.UTC)
	
	hasil := waktuDiWIB(nowUTC)
	
	// Yang diharapkan: Tanggal 14, Jam 00.00 WIB
	if hasil.Day() != 14 {
		t.Errorf("Ekspektasi tanggal 14, tapi dapat %d", hasil.Day())
	}
	if hasil.Hour() != 0 || hasil.Minute() != 0 {
		t.Errorf("Ekspektasi jam 00:00, tapi dapat %02d:%02d", hasil.Hour(), hasil.Minute())
	}
	if hasil.Location() != WIB {
		t.Errorf("Ekspektasi zona WIB, tapi dapat %v", hasil.Location())
	}
}