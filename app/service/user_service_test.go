package service_test

import (
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/helper"
)

func ptrBool(b bool) *bool { return &b }

// ===================== Hak akses =====================

func TestUsers_HanyaAdmin(t *testing.T) {
	env := newAkunEnv(t)

	tests := []struct {
		name       string
		token      string
		wantStatus int
	}{
		{"tanpa token", "", http.StatusUnauthorized},
		{"petugas", env.token(t, idPetugas), http.StatusForbidden},
		{"pengunjung", env.token(t, idPengunjung), http.StatusForbidden},
		{"admin", env.token(t, idAdmin), http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code, _ := env.do(t, http.MethodGet, "/api/users", tt.token, nil); code != tt.wantStatus {
				t.Errorf("status = %d, mau %d", code, tt.wantStatus)
			}
		})
	}
}

// ===================== List, Detail, Create =====================

func TestUsersList_Pagination(t *testing.T) {
	env := newAkunEnv(t) // 4 user: id 1..4
	admin := env.token(t, idAdmin)

	code, resp := env.do(t, http.MethodGet, "/api/users?limit=3", admin, nil)
	if code != http.StatusOK {
		t.Fatalf("halaman 1: status = %d", code)
	}
	hal1 := akunDecode[[]model.UserResponse](t, resp.Data)
	if len(hal1) != 3 || hal1[0].ID != 1 || hal1[2].ID != 3 {
		t.Fatalf("halaman 1 = %+v, mau id 1..3", hal1)
	}
	if resp.Meta.NextCursor == "" || resp.Meta.Limit != 3 {
		t.Fatalf("meta = %+v, mau next_cursor terisi dan limit 3", resp.Meta)
	}

	// next_cursor harus bisa langsung dipakai untuk halaman berikutnya.
	code, resp = env.do(t, http.MethodGet, "/api/users?limit=3&cursor="+resp.Meta.NextCursor, admin, nil)
	if code != http.StatusOK {
		t.Fatalf("halaman 2: status = %d", code)
	}
	hal2 := akunDecode[[]model.UserResponse](t, resp.Data)
	if len(hal2) != 1 || hal2[0].ID != 4 {
		t.Fatalf("halaman 2 = %+v, mau hanya id 4", hal2)
	}
	if resp.Meta.NextCursor != "" {
		t.Errorf("halaman terakhir tidak boleh punya next_cursor, dapat %q", resp.Meta.NextCursor)
	}
}

func TestUsersList_CursorTidakValidMulaiDariAwal(t *testing.T) {
	env := newAkunEnv(t)
	code, resp := env.do(t, http.MethodGet, "/api/users?limit=2&cursor=%%%", env.token(t, idAdmin), nil)
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if got := akunDecode[[]model.UserResponse](t, resp.Data); len(got) != 2 || got[0].ID != 1 {
		t.Errorf("hasil = %+v, mau mulai dari id 1", got)
	}
}

func TestUsersDetail(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		wantStatus int
	}{
		{"ada", "/api/users/3", http.StatusOK},
		{"tidak ada", "/api/users/999", http.StatusNotFound},
		{"id bukan angka", "/api/users/abc", http.StatusBadRequest},
		{"id nol", "/api/users/0", http.StatusBadRequest},
	}
	env := newAkunEnv(t)
	admin := env.token(t, idAdmin)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, resp := env.do(t, http.MethodGet, tt.path, admin, nil)
			if code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}
			if code == http.StatusOK {
				if u := akunDecode[model.UserResponse](t, resp.Data); u.ID != 3 || u.RoleName != model.RolePengunjung {
					t.Errorf("data = %+v", u)
				}
			}
		})
	}
}

func TestUsersCreate(t *testing.T) {
	tests := []struct {
		name       string
		body       any
		wantStatus int
	}{
		{"sukses sebagai petugas", model.CreateUserRequest{Nama: "Sari", Email: "sari@example.com", Password: "rahasia123", RoleID: rolePetugasID}, http.StatusCreated},
		{"email sudah terdaftar", model.CreateUserRequest{Nama: "Sari", Email: "umum@example.com", Password: "rahasia123", RoleID: rolePetugasID}, http.StatusConflict},
		{"role tidak ada", model.CreateUserRequest{Nama: "Sari", Email: "sari@example.com", Password: "rahasia123", RoleID: 99}, http.StatusBadRequest},
		{"password terlalu pendek", model.CreateUserRequest{Nama: "Sari", Email: "sari@example.com", Password: "123", RoleID: rolePetugasID}, http.StatusBadRequest},
		{"body bukan JSON", `{`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			code, resp := env.do(t, http.MethodPost, "/api/users", env.token(t, idAdmin), tt.body)
			if code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}
			if code == http.StatusCreated {
				u := akunDecode[model.UserResponse](t, resp.Data)
				if u.RoleName != model.RolePetugas || !u.IsActive {
					t.Errorf("user = %+v, mau petugas aktif", u)
				}
				if env.db.users[u.ID].PasswordHash == "rahasia123" {
					t.Errorf("password tidak di-hash")
				}
			}
		})
	}
}

// ===================== UpdateRole =====================

func patchRole(t *testing.T, env *akunEnv, token string, id int64, roleID int64) (int, akunResp) {
	t.Helper()
	return env.do(t, http.MethodPatch, "/api/users/"+strconv.FormatInt(id, 10)+"/role", token, model.UpdateUserRoleRequest{RoleID: roleID})
}

func TestUpdateRole_Sukses(t *testing.T) {
	env := newAkunEnv(t)
	code, resp := patchRole(t, env, env.token(t, idAdmin), idPengunjung, rolePetugasID)
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
	if u := akunDecode[model.UserResponse](t, resp.Data); u.RoleName != model.RolePetugas {
		t.Errorf("role = %q, mau petugas", u.RoleName)
	}
}

func TestUpdateRole_Ditolak(t *testing.T) {
	tests := []struct {
		name       string
		id         int64
		roleID     int64
		wantStatus int
	}{
		{"role tidak ada", idPengunjung, 99, http.StatusBadRequest},
		{"user tidak ada", 999, rolePetugasID, http.StatusNotFound},
		{"admin terakhir diturunkan", idAdmin, rolePetugasID, http.StatusConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			code, resp := patchRole(t, env, env.token(t, idAdmin), tt.id, tt.roleID)
			if code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}
			if tt.wantStatus == http.StatusConflict {
				if resp.pesan() != "tidak bisa mengubah admin terakhir" {
					t.Errorf("pesan = %q", resp.pesan())
				}
				if env.db.users[idAdmin].RoleID != roleAdminID {
					t.Errorf("role admin terakhir berubah padahal ditolak")
				}
			}
		})
	}
}

func TestUpdateRole_AdminBolehDiturunkanBilaMasihAdaAdminLain(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahUser(5, "Admin Dua", "admin2@example.com", roleAdminID, true)

	// Admin 1 menurunkan dirinya sendiri; admin 5 masih ada.
	code, resp := patchRole(t, env, env.token(t, idAdmin), idAdmin, rolePetugasID)
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}

	// Sekarang admin 5 yang tersisa: tidak boleh diturunkan lagi.
	code, _ = patchRole(t, env, env.token(t, 5), 5, roleUmumID)
	if code != http.StatusConflict {
		t.Fatalf("admin terakhir: status = %d, mau 409", code)
	}
}

// Admin yang sudah nonaktif tidak dihitung sebagai admin aktif.
func TestUpdateRole_AdminNonaktifTidakMenyelamatkan(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahUser(5, "Admin Lama", "lama@example.com", roleAdminID, false)

	code, _ := patchRole(t, env, env.token(t, idAdmin), idAdmin, rolePetugasID)
	if code != http.StatusConflict {
		t.Fatalf("status = %d, mau 409 (admin nonaktif tidak dihitung)", code)
	}
}

// Mengubah role admin yang SUDAH nonaktif tidak mengurangi admin aktif, jadi boleh.
func TestUpdateRole_AdminNonaktifBolehDiturunkan(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahUser(5, "Admin Lama", "lama@example.com", roleAdminID, false)

	if code, resp := patchRole(t, env, env.token(t, idAdmin), 5, roleUmumID); code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
}

func TestUpdateRole_NaikkanKeAdminTidakDicegah(t *testing.T) {
	env := newAkunEnv(t)
	if code, _ := patchRole(t, env, env.token(t, idAdmin), idPengunjung, roleAdminID); code != http.StatusOK {
		t.Fatalf("status = %d, mau 200", code)
	}
}

func TestUpdateRole_ParameterTidakValid(t *testing.T) {
	env := newAkunEnv(t)
	admin := env.token(t, idAdmin)

	if code, _ := env.do(t, http.MethodPatch, "/api/users/abc/role", admin, model.UpdateUserRoleRequest{RoleID: 2}); code != http.StatusBadRequest {
		t.Errorf("id bukan angka: status = %d, mau 400", code)
	}
	if code, _ := env.do(t, http.MethodPatch, "/api/users/3/role", admin, `{`); code != http.StatusBadRequest {
		t.Errorf("body bukan JSON: status = %d, mau 400", code)
	}
	if code, _ := env.do(t, http.MethodPatch, "/api/users/3/role", admin, map[string]any{}); code != http.StatusBadRequest {
		t.Errorf("role_id kosong: status = %d, mau 400", code)
	}
}

// ===================== UpdateStatus =====================

func patchStatus(t *testing.T, env *akunEnv, token string, id int64, body any) (int, akunResp) {
	t.Helper()
	return env.do(t, http.MethodPatch, "/api/users/"+strconv.FormatInt(id, 10)+"/status", token, body)
}

func TestUpdateStatus_NonaktifkanUser(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "rt-1", time.Hour)
	env.db.tambahToken(idPengunjung, "rt-2", time.Hour)
	env.db.tambahToken(idPetugas, "rt-petugas", time.Hour) // milik user lain, tidak boleh ikut

	code, resp := patchStatus(t, env, env.token(t, idAdmin), idPengunjung, model.UpdateUserStatusRequest{IsActive: ptrBool(false)})
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
	if u := akunDecode[model.UserResponse](t, resp.Data); u.IsActive {
		t.Errorf("is_active masih true")
	}
	if n := env.db.aktifToken(idPengunjung); n != 0 {
		t.Errorf("refresh token aktif tersisa = %d, mau 0", n)
	}
	if n := env.db.aktifToken(idPetugas); n != 1 {
		t.Errorf("refresh token user lain terpengaruh: tersisa %d, mau 1", n)
	}
}

// Skenario utama Tugas 2: setelah dinonaktifkan, access token lama dan refresh token lama sama-sama mati.
func TestUpdateStatus_TokenLamaLangsungMati(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idPengunjung, "rt-umum", time.Hour)
	tokenUmum := env.token(t, idPengunjung)

	if code, _ := env.do(t, http.MethodGet, "/api/auth/me", tokenUmum, nil); code != http.StatusOK {
		t.Fatalf("sebelum dinonaktifkan: status = %d, mau 200", code)
	}
	if code, resp := patchStatus(t, env, env.token(t, idAdmin), idPengunjung, model.UpdateUserStatusRequest{IsActive: ptrBool(false)}); code != http.StatusOK {
		t.Fatalf("menonaktifkan: status = %d (%s)", code, resp.pesan())
	}

	if code, _ := env.do(t, http.MethodGet, "/api/auth/me", tokenUmum, nil); code != http.StatusForbidden {
		t.Errorf("access token lama: status = %d, mau 403", code)
	}
	if code, _ := env.do(t, http.MethodPost, "/api/auth/refresh", "", model.RefreshTokenRequest{RefreshToken: "rt-umum"}); code != http.StatusUnauthorized {
		t.Errorf("refresh token lama: status = %d, mau 401", code)
	}
}

func TestUpdateStatus_AktifkanKembaliTidakMencabutToken(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idNonaktif, "rt-baru", time.Hour)

	code, resp := patchStatus(t, env, env.token(t, idAdmin), idNonaktif, model.UpdateUserStatusRequest{IsActive: ptrBool(true)})
	if code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
	if !env.db.users[idNonaktif].IsActive {
		t.Errorf("user belum aktif")
	}
	if n := env.db.aktifToken(idNonaktif); n != 1 {
		t.Errorf("mengaktifkan tidak boleh mencabut token: tersisa %d, mau 1", n)
	}
}

func TestUpdateStatus_AdminTerakhirTidakBolehDinonaktifkan(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahToken(idAdmin, "rt-admin", time.Hour)

	code, resp := patchStatus(t, env, env.token(t, idAdmin), idAdmin, model.UpdateUserStatusRequest{IsActive: ptrBool(false)})
	if code != http.StatusConflict || resp.pesan() != "tidak bisa mengubah admin terakhir" {
		t.Fatalf("%d %q, mau 409 \"tidak bisa mengubah admin terakhir\"", code, resp.pesan())
	}
	if !env.db.users[idAdmin].IsActive || env.db.aktifToken(idAdmin) != 1 {
		t.Errorf("admin terakhir atau token-nya berubah padahal ditolak")
	}
}

func TestUpdateStatus_AdminBolehDinonaktifkanBilaAdaAdminLain(t *testing.T) {
	env := newAkunEnv(t)
	env.db.tambahUser(5, "Admin Dua", "admin2@example.com", roleAdminID, true)

	if code, resp := patchStatus(t, env, env.token(t, 5), idAdmin, model.UpdateUserStatusRequest{IsActive: ptrBool(false)}); code != http.StatusOK {
		t.Fatalf("status = %d (%s), mau 200", code, resp.pesan())
	}
	// Admin 5 sekarang yang terakhir.
	if code, _ := patchStatus(t, env, env.token(t, 5), 5, model.UpdateUserStatusRequest{IsActive: ptrBool(false)}); code != http.StatusConflict {
		t.Fatalf("admin terakhir: status = %d, mau 409", code)
	}
}

// Jika mencabut token gagal, status akun tidak boleh berubah (satu transaksi).
func TestUpdateStatus_GagalCabutToken_Rollback(t *testing.T) {
	env := newAkunEnv(t)
	env.db.failOn["RevokeAllTokensByUserID"] = errors.New("deadlock")

	code, resp := patchStatus(t, env, env.token(t, idAdmin), idPengunjung, model.UpdateUserStatusRequest{IsActive: ptrBool(false)})
	if code != http.StatusInternalServerError {
		t.Fatalf("status = %d, mau 500", code)
	}
	if resp.pesan() == "deadlock" {
		t.Errorf("detail error internal bocor ke client")
	}
	if !env.db.users[idPengunjung].IsActive {
		t.Errorf("status berubah padahal pencabutan token gagal (rollback tidak jalan)")
	}
}

func TestUpdateStatus_Ditolak(t *testing.T) {
	tests := []struct {
		name       string
		id         int64
		body       any
		wantStatus int
	}{
		{"user tidak ada", 999, model.UpdateUserStatusRequest{IsActive: ptrBool(false)}, http.StatusNotFound},
		{"is_active tidak dikirim", idPengunjung, map[string]any{}, http.StatusBadRequest},
		{"body bukan JSON", idPengunjung, `{`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := newAkunEnv(t)
			if code, resp := patchStatus(t, env, env.token(t, idAdmin), tt.id, tt.body); code != tt.wantStatus {
				t.Fatalf("status = %d (%s), mau %d", code, resp.pesan(), tt.wantStatus)
			}
		})
	}
}

// Token yang dibuat oleh helper dipakai juga di atas; pastikan jelas bahwa ia valid.
func TestHelperToken_Valid(t *testing.T) {
	env := newAkunEnv(t)
	if _, err := helper.ValidateAccessToken(env.token(t, idAdmin), akunSecret); err != nil {
		t.Fatalf("token uji tidak valid: %v", err)
	}
}
