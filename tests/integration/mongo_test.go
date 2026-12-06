package integration

import (
	"testing"
	"time"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
)

var wib = time.FixedZone("WIB", 7*3600)

func jamWIB(jam, menit int) time.Time {
	return time.Date(2026, 11, 14, jam, menit, 0, 0, wib)
}

type langkah struct {
	tiketID    int64
	layananID  int64
	statusLama string
	statusBaru string
	waktu      time.Time
}

func TestStatistikLayananDariMongo(t *testing.T) {
	ctx := konteks(t)
	repo := repository.NewRiwayatRepository(mongoUji(t))
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatal(err)
	}

	data := []langkah{
		{1, 7, "", model.StatusMenunggu, jamWIB(8, 0)},
		{1, 7, model.StatusMenunggu, model.StatusDipanggil, jamWIB(8, 10)},
		{1, 7, model.StatusDipanggil, model.StatusSelesai, jamWIB(8, 15)},
		{2, 7, "", model.StatusMenunggu, jamWIB(8, 30)},
		{2, 7, model.StatusMenunggu, model.StatusDipanggil, jamWIB(8, 50)},
		{3, 7, "", model.StatusMenunggu, jamWIB(9, 5)},
		{3, 7, model.StatusMenunggu, model.StatusBatal, jamWIB(9, 20)},
		{4, 7, "", model.StatusMenunggu, jamWIB(9, 10)},
		{5, 8, "", model.StatusMenunggu, jamWIB(9, 0)},
		{6, 7, "", model.StatusMenunggu, jamWIB(23, 0).AddDate(0, 0, -1)},
	}
	for i, d := range data {
		_, err := repo.CatatSekali(ctx, int64(i+1), model.RiwayatTiket{
			TiketID: d.tiketID, LayananID: d.layananID, UserID: d.tiketID,
			StatusLama: d.statusLama, StatusBaru: d.statusBaru, Waktu: d.waktu,
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	dari := jamWIB(0, 0)
	stat, err := repo.Statistik(ctx, 7, dari, dari.AddDate(0, 0, 1), "+07:00")
	if err != nil {
		t.Fatal(err)
	}

	if stat.TotalTiket != 4 {
		t.Errorf("total_tiket = %d, mau 4", stat.TotalTiket)
	}
	wantStatus := map[string]int{
		model.StatusSelesai: 1, model.StatusDipanggil: 1, model.StatusBatal: 1, model.StatusMenunggu: 1,
	}
	if len(stat.JumlahPerStatus) != len(wantStatus) {
		t.Errorf("jumlah_per_status = %v, mau %v", stat.JumlahPerStatus, wantStatus)
	}
	for s, n := range wantStatus {
		if stat.JumlahPerStatus[s] != n {
			t.Errorf("jumlah_per_status = %v, mau %v", stat.JumlahPerStatus, wantStatus)
			break
		}
	}
	if len(stat.PerJam) != 2 || stat.PerJam[0] != (model.StatistikJam{Jam: 8, Jumlah: 2}) || stat.PerJam[1] != (model.StatistikJam{Jam: 9, Jumlah: 2}) {
		t.Errorf("per_jam = %v, mau jam 8 dan 9 masing-masing 2", stat.PerJam)
	}
	if stat.JamTersibuk == nil || *stat.JamTersibuk != 8 {
		t.Errorf("jam_tersibuk = %v, mau 8", stat.JamTersibuk)
	}
	if stat.RataTungguMenit != 15 || stat.MaksTungguMenit != 20 || stat.RataLayananMenit != 5 {
		t.Errorf("durasi = tunggu %.1f, maks %.1f, layanan %.1f; mau 15, 20, 5",
			stat.RataTungguMenit, stat.MaksTungguMenit, stat.RataLayananMenit)
	}
}

func TestStatistikLayananKosong(t *testing.T) {
	ctx := konteks(t)
	repo := repository.NewRiwayatRepository(mongoUji(t))

	dari := jamWIB(0, 0)
	stat, err := repo.Statistik(ctx, 99, dari, dari.AddDate(0, 0, 1), "+07:00")
	if err != nil {
		t.Fatal(err)
	}
	if stat.TotalTiket != 0 || len(stat.JumlahPerStatus) != 0 || len(stat.PerJam) != 0 || stat.JamTersibuk != nil {
		t.Errorf("statistik kosong = %+v", stat)
	}
}

func TestRiwayatIdempotenPerOutbox(t *testing.T) {
	ctx := konteks(t)
	repo := repository.NewRiwayatRepository(mongoUji(t))
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatal(err)
	}

	rw := model.RiwayatTiket{TiketID: 1, LayananID: 7, UserID: 1, StatusBaru: model.StatusMenunggu, Waktu: jamWIB(8, 0)}
	for i, want := range []bool{true, false, false} {
		baru, err := repo.CatatSekali(ctx, 10, rw)
		if err != nil {
			t.Fatal(err)
		}
		if baru != want {
			t.Fatalf("percobaan ke-%d: baru = %v, mau %v", i+1, baru, want)
		}
	}

	items, err := repo.ListByTiket(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 {
		t.Fatalf("riwayat = %d dokumen, mau 1", len(items))
	}
}

func TestNotifikasiIdempotenPerEvent(t *testing.T) {
	ctx := konteks(t)
	repo := repository.NewNotifikasiRepository(mongoUji(t))
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatal(err)
	}

	for i, want := range []bool{true, false} {
		n := &model.Notifikasi{UserID: 1, TiketID: 1, Judul: "Giliran Anda", Pesan: "A-001 dipanggil"}
		baru, err := repo.CreateSekali(ctx, "outbox-5:dipanggil", n)
		if err != nil {
			t.Fatal(err)
		}
		if baru != want {
			t.Fatalf("percobaan ke-%d: baru = %v, mau %v", i+1, baru, want)
		}
	}

	for range 2 {
		if err := repo.Create(ctx, &model.Notifikasi{UserID: 1, TiketID: 2, Judul: "Info", Pesan: "tanpa event key"}); err != nil {
			t.Fatalf("notifikasi tanpa event key tidak boleh bentrok: %v", err)
		}
	}

	items, _, err := repo.ListByUser(ctx, 1, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("notifikasi = %d, mau 3", len(items))
	}
}

func TestNotifikasiJumlahBelumDibacaDanBacaSemua(t *testing.T) {
	ctx := konteks(t)
	repo := repository.NewNotifikasiRepository(mongoUji(t))
	if err := repo.EnsureIndexes(ctx); err != nil {
		t.Fatal(err)
	}

	var pertama model.Notifikasi
	for i, userID := range []int64{1, 1, 1, 2} {
		n := model.Notifikasi{UserID: userID, TiketID: int64(i + 1), Judul: "Info", Pesan: "uji"}
		if err := repo.Create(ctx, &n); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			pertama = n
		}
	}
	if _, err := repo.MarkRead(ctx, pertama.ID, 1); err != nil {
		t.Fatal(err)
	}

	jumlah := func(userID int64) int64 {
		t.Helper()
		n, err := repo.CountUnread(ctx, userID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := jumlah(1); n != 2 {
		t.Fatalf("belum dibaca user 1 = %d, mau 2", n)
	}

	diperbarui, err := repo.MarkAllRead(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if diperbarui != 2 {
		t.Fatalf("diperbarui = %d, mau 2", diperbarui)
	}
	if n := jumlah(1); n != 0 {
		t.Fatalf("belum dibaca user 1 setelah baca semua = %d, mau 0", n)
	}
	if n := jumlah(2); n != 1 {
		t.Fatalf("notifikasi user 2 ikut berubah: belum dibaca = %d, mau 1", n)
	}

	diperbarui, err = repo.MarkAllRead(ctx, 1)
	if err != nil || diperbarui != 0 {
		t.Fatalf("baca semua kedua kali: diperbarui=%d err=%v, mau 0", diperbarui, err)
	}
}
