package service_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/helper"
)

// ===================== Register =====================

func TestRegister(t *testing.T) {
	tests := []struct {
		name       string
		body       any
		wantStatus int
		wantCode   string
	}{
		{"sukses", model.RegisterRequest{Nama: "Budi", Email: "budi@example.com", Password: "rahasia123"}, http.StatusCreated, ""},
		{"email sudah terdaftar", model.RegisterRequest{Nama: "Budi", Email: "admin@example.com", Password: "rahasia123"}, http.StatusConflict, "CONFLICT"},
		{"email tidak valid", model.RegisterRequest{Nama: "Budi", Email: "bukan-email", Password: "rahasia123"}, http.StatusBadRequest, "BAD_REQUEST"},
		{"password terlalu pendek", model.RegisterRequest{Nama: "Budi", Email: "budi@example.com", Password: "12345"}, http.StatusBadRequest, "BAD_REQUEST"},
		{"nama kosong", model.RegisterRequest{Email: "budi@example.com", Password: "rahasia123"}, http.StatusBadRequest, "BAD_REQUEST"},
		{"body bukan JSON", `{nama:`, http.StatusBadRequest, "BAD_REQUEST"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			jumlahSebelum := len(env.db.users)

			code, resp := env.do(t, http.MethodPost, "/api/auth/register", "", tt.body)
			if code != tt.wantStatus || resp.kode() != tt.wantCode {
				t.Fatalf("dapat %d %q (%s), mau %d %q", code, resp.kode(), resp.pesan(), tt.wantStatus, tt.wantCode)
			}

			if tt.wantStatus != http.StatusCreated {
				if len(env.db.users) != jumlahSebelum {
					t.Errorf("user bertambah padahal request ditolak")
				}
				return
			}

			// Registrasi publik selalu berperan pengunjung, aktif, dan tidak membocorkan password.
			u := akunDecode[model.UserResponse](t, resp.Data)
			if u.RoleName != model.RolePengunjung || !u.IsActive {
				t.Errorf("role=%q aktif=%v, mau pengunjung dan aktif", u.RoleName, u.IsActive)
			}
			if strings.Contains(string(resp.Data), "password") {
				t.Errorf("response memuat field password: %s", resp.Data)
			}
			tersimpan := env.db.users[u.ID]
			if tersimpan == nil || tersimpan.PasswordHash == "" || tersimpan.PasswordHash == "rahasia123" {
				t.Errorf("password harus tersimpan sebagai hash")
			}
		})
	}
}

func TestRegister_RoleBawaanHilang(t *testing.T) {
	env := newAkunEnv(t)
	delete(env.db.roles, roleUmumID)

	code, resp := env.do(t, http.MethodPost, "/api/auth/register", "",
		model.RegisterRequest{Nama: "Budi", Email: "budi@example.com", Password: "rahasia123"})
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d (%s), mau 500", code, resp.pesan())
	}
}

// ===================== Login =====================

func TestLogin(t *testing.T) {
	tests := []struct {
		name       string
		body       any
		wantStatus int
		wantCode   string
	}{
		{"sukses", model.LoginRequest{Email: "umum@example.com", Password: akunPassword}, http.StatusOK, ""},
		{"password salah", model.LoginRequest{Email: "umum@example.com", Password: "salah-total"}, http.StatusUnauthorized, "UNAUTHORIZED"},
		{"email tidak terdaftar", model.LoginRequest{Email: "hantu@example.com", Password: akunPassword}, http.StatusUnauthorized, "UNAUTHORIZED"},
		{"akun nonaktif", model.LoginRequest{Email: "nonaktif@example.com", Password: akunPassword}, http.StatusForbidden, "FORBIDDEN"},
		{"email kosong", model.LoginRequest{Password: akunPassword}, http.StatusBadRequest, "BAD_REQUEST"},
		{"body bukan JSON", `{email:`, http.StatusBadRequest, "BAD_REQUEST"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			code, resp := env.do(t, http.MethodPost, "/api/auth/login", "", tt.body)
			if code != tt.wantStatus || resp.kode() != tt.wantCode {
				t.Fatalf("dapat %d %q (%s), mau %d %q", code, resp.kode(), resp.pesan(), tt.wantStatus, tt.wantCode)
			}
			if tt.wantStatus != http.StatusOK {
				if len(env.db.tokens) != 0 {
					t.Errorf("login gagal tidak boleh menerbitkan refresh token")
				}
				return
			}

			tok := akunDecode[model.TokenResponse](t, resp.Data)
			if tok.TokenType != "Bearer" || tok.ExpiresIn != 900 {
				t.Errorf("token_type=%q expires_in=%d, mau Bearer dan 900", tok.TokenType, tok.ExpiresIn)
			}
			claims, err := helper.ValidateAccessToken(tok.AccessToken, akunSecret)
			if err != nil || claims.UserID != idPengunjung || claims.Role != model.RolePengunjung {
				t.Errorf("klaim access token salah: %+v (err=%v)", claims, err)
			}
			// Yang disimpan di database adalah HASH refresh token, bukan token mentah.
			if _, mentah := env.db.tokens[tok.RefreshToken]; mentah {
				t.Errorf("refresh token mentah tersimpan di database")
			}
			if _, ok := env.db.tokens[helper.HashToken(tok.RefreshToken)]; !ok {
				t.Errorf("hash refresh token tidak tersimpan")
			}
		})
	}
}

// Pesan untuk email tak dikenal dan password salah harus sama persis (mencegah enumerasi akun).
func TestLogin_PesanSamaUntukEmailDanPasswordSalah(t *testing.T) {
	env := newAkunEnv(t)
	_, a := env.do(t, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: "umum@example.com", Password: "salah-total"})
	_, b := env.do(t, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: "hantu@example.com", Password: "salah-total"})
	if a.pesan() != b.pesan() {
		t.Errorf("pesan berbeda: %q vs %q", a.pesan(), b.pesan())
	}
}

// ===================== Refresh =====================

func TestRefresh_Sukses_RotasiTokenLama(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "refresh-lama", time.Hour)

	code, resp := env.do(t, http.MethodPost, "/api/auth/refresh", "", model.RefreshTokenRequest{RefreshToken: "refresh-lama"})
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}

	tok := akunDecode[model.TokenResponse](t, resp.Data)
	if tok.RefreshToken == "" || tok.RefreshToken == "refresh-lama" {
		t.Errorf("refresh token baru harus berbeda dari yang lama")
	}
	if env.db.tokens[helper.HashToken("refresh-lama")].RevokedAt == nil {
		t.Errorf("refresh token lama harus dicabut setelah rotasi")
	}
	if _, ok := env.db.tokens[helper.HashToken(tok.RefreshToken)]; !ok {
		t.Errorf("refresh token baru harus tersimpan")
	}
}

func TestRefresh_Ditolak(t *testing.T) {
	tests := []struct {
		name       string
		siapkan    func(env *akunEnv)
		body       any
		wantStatus int
	}{
		{"token tidak ditemukan", func(*akunEnv) {}, model.RefreshTokenRequest{RefreshToken: "tidak-ada"}, http.StatusUnauthorized},
		{"token kedaluwarsa", func(e *akunEnv) { e.db.tambahToken(idPengunjung, "kedaluwarsa", -time.Minute) }, model.RefreshTokenRequest{RefreshToken: "kedaluwarsa"}, http.StatusUnauthorized},
		{"token sudah dicabut", func(e *akunEnv) {
			tk := e.db.tambahToken(idPengunjung, "dicabut", time.Hour)
			now := time.Now()
			tk.RevokedAt = &now
		}, model.RefreshTokenRequest{RefreshToken: "dicabut"}, http.StatusUnauthorized},
		{"akun nonaktif", func(e *akunEnv) { e.db.tambahToken(idNonaktif, "milik-nonaktif", time.Hour) }, model.RefreshTokenRequest{RefreshToken: "milik-nonaktif"}, http.StatusForbidden},
		{"pemilik token sudah tidak ada", func(e *akunEnv) { e.db.tambahToken(99, "yatim", time.Hour) }, model.RefreshTokenRequest{RefreshToken: "yatim"}, http.StatusNotFound},
		{"body kosong", func(*akunEnv) {}, model.RefreshTokenRequest{}, http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			tt.siapkan(env)
			sebelum := len(env.db.tokens)

			code, resp := env.do(t, http.MethodPost, "/api/auth/refresh", "", tt.body)
			if code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}
			if len(env.db.tokens) != sebelum {
				t.Errorf("request ditolak tidak boleh menerbitkan token baru")
			}
		})
	}
}

// Token yang sudah dipakai untuk refresh tidak boleh dipakai lagi.
func TestRefresh_TokenDipakaiUlang(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "sekali-pakai", time.Hour)
	body := model.RefreshTokenRequest{RefreshToken: "sekali-pakai"}

	if code, resp := env.do(t, http.MethodPost, "/api/auth/refresh", "", body); code != http.StatusOK {
		t.Fatalf("pemakaian pertama: status = %d (%s), mau 200", code, resp.pesan())
	}
	code, resp := env.do(t, http.MethodPost, "/api/auth/refresh", "", body)
	if code != http.StatusUnauthorized {
		t.Fatalf("pemakaian kedua: status = %d (%s), mau 401", code, resp.pesan())
	}
}

// Bila menyimpan token baru gagal, token lama tidak boleh ikut hangus (transaksi di-rollback).
func TestRefresh_GagalSimpanTokenBaru_Rollback(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "lama", time.Hour)
	env.db.failOn["CreateToken"] = errors.New("disk penuh")

	code, _ := env.do(t, http.MethodPost, "/api/auth/refresh", "", model.RefreshTokenRequest{RefreshToken: "lama"})
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, mau 500", code)
	}
	if env.db.tokens[helper.HashToken("lama")].RevokedAt != nil {
		t.Errorf("token lama tercabut padahal rotasi gagal (rollback tidak jalan)")
	}
}

// ===================== Logout =====================

func TestLogout(t *testing.T) {
	tests := []struct {
		name        string
		pakaiToken  bool
		siapkan     func(env *akunEnv)
		refresh     string
		wantStatus  int
		wantDicabut bool
	}{
		{"sukses", true, func(e *akunEnv) { e.db.tambahToken(idPengunjung, "rt-saya", time.Hour) }, "rt-saya", http.StatusOK, true},
		{"sudah dicabut sebelumnya tetap 200", true, func(e *akunEnv) {
			tk := e.db.tambahToken(idPengunjung, "rt-saya", time.Hour)
			now := time.Now()
			tk.RevokedAt = &now
		}, "rt-saya", http.StatusOK, true},
		{"tanpa access token", false, func(e *akunEnv) { e.db.tambahToken(idPengunjung, "rt-saya", time.Hour) }, "rt-saya", http.StatusUnauthorized, false},
		{"refresh token milik orang lain", true, func(e *akunEnv) { e.db.tambahToken(idPetugas, "rt-orang", time.Hour) }, "rt-orang", http.StatusForbidden, false},
		{"refresh token tidak ada", true, func(*akunEnv) {}, "tidak-ada", http.StatusNotFound, false},
		{"refresh token kosong", true, func(*akunEnv) {}, "", http.StatusBadRequest, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			tt.siapkan(env)

			access := ""
			if tt.pakaiToken {
				access = env.token(t, idPengunjung)
			}
			code, resp := env.do(t, http.MethodPost, "/api/auth/logout", access, model.LogoutRequest{RefreshToken: tt.refresh})
			if code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}

			if tk, ada := env.db.tokens[helper.HashToken(tt.refresh)]; ada {
				if dicabut := tk.RevokedAt != nil; dicabut != tt.wantDicabut {
					t.Errorf("token dicabut = %v, mau %v", dicabut, tt.wantDicabut)
				}
			}
		})
	}
}

// Setelah logout, refresh token itu tidak bisa ditukar lagi.
func TestLogout_LaluRefreshDitolak(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "rt-saya", time.Hour)

	if code, _ := env.do(t, http.MethodPost, "/api/auth/logout", env.token(t, idPengunjung), model.LogoutRequest{RefreshToken: "rt-saya"}); code != http.StatusOK {
		t.Fatalf("logout gagal: %d", code)
	}
	code, _ := env.do(t, http.MethodPost, "/api/auth/refresh", "", model.RefreshTokenRequest{RefreshToken: "rt-saya"})
	if code != http.StatusUnauthorized {
		t.Fatalf("refresh setelah logout: status = %d, mau 401", code)
	}
}

// ===================== Me dan status akun (middleware.Auth) =====================

func TestMe(t *testing.T) {
	env := newAkunEnv(t)

	code, resp := env.do(t, http.MethodGet, "/api/auth/me", env.token(t, idPetugas), nil)
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
	u := akunDecode[model.UserResponse](t, resp.Data)
	if u.ID != idPetugas || u.RoleName != model.RolePetugas {
		t.Errorf("profil = %+v, mau petugas id %d", u, idPetugas)
	}
}

func TestMe_TanpaTokenAtauTokenPalsu(t *testing.T) {
	env := newAkunEnv(t)

	if code, _ := env.do(t, http.MethodGet, "/api/auth/me", "", nil); code != http.StatusUnauthorized {
		t.Errorf("tanpa token: status = %d, mau 401", code)
	}
	if code, _ := env.do(t, http.MethodGet, "/api/auth/me", "bukan.jwt.asli", nil); code != http.StatusUnauthorized {
		t.Errorf("token palsu: status = %d, mau 401", code)
	}
}

// Akun yang dinonaktifkan ditolak LANGSUNG walau access token-nya masih berlaku.
func TestAuth_AkunNonaktifDitolakMeskiTokenMasihBerlaku(t *testing.T) {
	env := newAkunEnv(t)
	token := env.token(t, idPengunjung) // token sah, masih berlaku 1 jam

	if code, _ := env.do(t, http.MethodGet, "/api/auth/me", token, nil); code != http.StatusOK {
		t.Fatalf("sebelum dinonaktifkan: status = %d, mau 200", code)
	}

	env.db.users[idPengunjung].IsActive = false

	code, resp := env.do(t, http.MethodGet, "/api/auth/me", token, nil)
	if code != http.StatusForbidden || resp.pesan() != "akun dinonaktifkan" {
		t.Fatalf("sesudah dinonaktifkan: %d %q, mau 403 \"akun dinonaktifkan\"", code, resp.pesan())
	}

	// Berlaku juga untuk endpoint lain yang memakai middleware yang sama.
	code, _ = env.do(t, http.MethodPost, "/api/auth/logout", token, model.LogoutRequest{RefreshToken: "apa-saja"})
	if code != http.StatusForbidden {
		t.Errorf("logout oleh akun nonaktif: status = %d, mau 403", code)
	}
}

func TestAuth_AkunTidakAdaLagi(t *testing.T) {
	env := newAkunEnv(t)
	token := env.token(t, idPengunjung)
	delete(env.db.users, idPengunjung)

	code, resp := env.do(t, http.MethodGet, "/api/auth/me", token, nil)
	if code != http.StatusUnauthorized || resp.pesan() != "akun tidak ditemukan" {
		t.Fatalf("%d %q, mau 401 \"akun tidak ditemukan\"", code, resp.pesan())
	}
}

// Bila status akun tidak bisa diperiksa (database bermasalah), request ditolak, bukan diloloskan.
func TestAuth_GagalMemeriksaStatus_Ditolak(t *testing.T) {
	env := newAkunEnv(t)
	token := env.token(t, idAdmin)
	env.db.failOn["IsActive"] = errors.New("koneksi putus")

	code, resp := env.do(t, http.MethodGet, "/api/auth/me", token, nil)
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d (%s), mau 500", code, resp.pesan())
	}
	if strings.Contains(resp.pesan(), "koneksi putus") {
		t.Errorf("detail error internal bocor ke client: %q", resp.pesan())
	}
}
