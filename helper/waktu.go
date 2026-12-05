package helper

import "time"

// WIB adalah zona waktu Indonesia Barat (UTC+7).
// Menggunakan FixedZone karena image alpine di Docker tidak selalu punya tzdata.
var WIB = time.FixedZone("WIB", 7*60*60)

// Sekarang mengembalikan waktu saat ini dalam zona WIB.
func Sekarang() time.Time {
	return time.Now().In(WIB)
}

// HariIni mengembalikan tanggal hari ini pukul 00:00:00 WIB.
func HariIni() time.Time {
	return waktuDiWIB(time.Now())
}

// waktuDiWIB adalah fungsi internal untuk memudahkan unit test.
func waktuDiWIB(now time.Time) time.Time {
	t := now.In(WIB)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, WIB)
}