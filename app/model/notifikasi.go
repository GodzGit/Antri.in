package model

import "time"

type Notifikasi struct {
	ID        string    `json:"id"`
	UserID    int64     `json:"user_id"`
	TiketID   int64     `json:"tiket_id"`
	Judul     string    `json:"judul"`
	Pesan     string    `json:"pesan"`
	Dibaca    bool      `json:"dibaca"`
	CreatedAt time.Time `json:"created_at"`
}

type JumlahNotifikasi struct {
	BelumDibaca int64 `json:"belum_dibaca" example:"3"`
}

type HasilBacaSemua struct {
	Diperbarui int64 `json:"diperbarui" example:"3"`
}
