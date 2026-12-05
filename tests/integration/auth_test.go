package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/config"
	"github.com/GodzGit/Antri.in/database"
	"github.com/GodzGit/Antri.in/helper"
	"github.com/GodzGit/Antri.in/middleware"
	"github.com/GodzGit/Antri.in/route"
)

const (
	rahasiaUji   = "rahasia-uji-minimal-32-karakter-panjangnya"
	passwordUji  = "rahasia123"
	emailAdmin   = "admin@example.com"
	migrasiAkun1 = "000001_create_roles.up.sql"
)

// akunDB menyiapkan skema sementara berisi tabel auth (roles, permissions, role_permissions,
// users, refresh_tokens) beserta data role dan permission dari seeder.
func akunDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := postgresUji(t,
		migrasiAkun1,
		"000002_create_permissions.up.sql",
		"000003_create_role_permissions.up.sql",
		"000004_create_users.up.sql",
		"000005_create_refresh_tokens.up.sql",
	)
	if err := database.SeedRolesAndPermissions(konteks(t), pool); err != nil {
		t.Fatalf("seeder role: %v", err)
	}
	return pool
}

// akunApp memasang route auth dan user yang SAMA dengan production di atas repository sungguhan.
func akunApp(t *testing.T, pool *pgxpool.Pool) *fiber.App {
	t.Helper()
	users := repository.NewUserRepository(pool)
	roles := repository.NewRoleRepository(pool)
	tokens := repository.NewTokenRepository(pool)
	tx := repository.NewAccountTxManager(repository.NewTxManager(pool), users, tokens)
	cfg := config.JWTConfig{Secret: rahasiaUji, AccessTTL: 15 * time.Minute, RefreshTTL: time.Hour}

	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	api := app.Group("/api")
	auth := middleware.Auth(rahasiaUji, users)
	route.RegisterAuthRoutes(api, service.NewAuthService(users, roles, tokens, tx, cfg), auth)
	route.RegisterUserRoutes(api, service.NewUserService(users, roles, tx), auth)
	return app
}

func tambahUser(t *testing.T, pool *pgxpool.Pool, email, role string, aktif bool) int64 {
	t.Helper()
	hash, _ := bcrypt.GenerateFromPassword([]byte(passwordUji), bcrypt.MinCost)
	var id int64
	err := pool.QueryRow(konteks(t), `
		INSERT INTO users (nama, email, password_hash, role_id, is_active)
		VALUES ($1, $2, $3, (SELECT id FROM roles WHERE nama = $4), $5) RETURNING id`,
		email, email, string(hash), role, aktif).Scan(&id)
	if err != nil {
		t.Fatalf("menambah user %s: %v", email, err)
	}
	return id
}

type respAkun struct {
	Data    json.RawMessage `json:"data"`
	Message string          `json:"-"`
	Meta    struct {
		NextCursor string `json:"next_cursor"`
	} `json:"meta"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

func panggilAkun(t *testing.T, app *fiber.App, method, path, token string, body any) (int, respAkun) {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	var out respAkun
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func tokenAkun(t *testing.T, id int64, email, role string) string {
	t.Helper()
	tok, err := helper.GenerateAccessToken(id, email, role, rahasiaUji, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func jumlahAdminAktif(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	var n int
	err := pool.QueryRow(konteks(t), `
		SELECT COUNT(*) FROM users u JOIN roles r ON r.id = u.role_id
		WHERE r.nama = 'admin' AND u.is_active`).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// ===================== Tugas 1: SeedAdmin =====================

func TestSeedAdmin_BuatLaluIdempotent(t *testing.T) {
	pool := akunDB(t)
	ctx := konteks(t)

	if err := database.SeedAdmin(ctx, pool, emailAdmin, passwordUji); err != nil {
		t.Fatalf("SeedAdmin: %v", err)
	}

	var roleName, hash string
	var aktif bool
	err := pool.QueryRow(ctx, `
		SELECT r.nama, u.password_hash, u.is_active
		FROM users u JOIN roles r ON r.id = u.role_id WHERE u.email = $1`, emailAdmin).Scan(&roleName, &hash, &aktif)
	if err != nil {
		t.Fatalf("admin tidak dibuat: %v", err)
	}
	if roleName != model.RoleAdmin || !aktif {
		t.Errorf("role=%q aktif=%v, mau admin dan aktif", roleName, aktif)
	}
	if hash == passwordUji || bcrypt.CompareHashAndPassword([]byte(hash), []byte(passwordUji)) != nil {
		t.Errorf("password harus tersimpan sebagai hash bcrypt yang cocok dengan password asli")
	}

	// Dijalankan lagi (restart server) dengan password berbeda: tidak boleh mengubah apa pun.
	if err := database.SeedAdmin(ctx, pool, emailAdmin, "password-baru-lain"); err != nil {
		t.Fatalf("SeedAdmin kedua: %v", err)
	}
	var jumlah int
	var hash2 string
	_ = pool.QueryRow(ctx, `SELECT COUNT(*), MAX(password_hash) FROM users WHERE email = $1`, emailAdmin).Scan(&jumlah, &hash2)
	if jumlah != 1 || hash2 != hash {
		t.Errorf("seed kedua mengubah data: jumlah=%d, hash berubah=%v", jumlah, hash2 != hash)
	}
}

func TestSeedAdmin_DilewatiBilaEnvKosong(t *testing.T) {
	pool := akunDB(t)
	ctx := konteks(t)

	for _, c := range []struct{ email, password string }{{"", ""}, {emailAdmin, ""}, {"", passwordUji}} {
		if err := database.SeedAdmin(ctx, pool, c.email, c.password); err != nil {
			t.Errorf("SeedAdmin(%q, %q) harus melewati tanpa error, dapat %v", c.email, c.password, err)
		}
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	if n != 0 {
		t.Errorf("tidak boleh membuat user (tanpa password default), ada %d", n)
	}
}

func TestSeedAdmin_NilaiTidakLayakDitolak(t *testing.T) {
	pool := akunDB(t)
	ctx := konteks(t)

	if err := database.SeedAdmin(ctx, pool, "bukan-email", passwordUji); err == nil {
		t.Error("email tidak valid harus ditolak")
	}
	if err := database.SeedAdmin(ctx, pool, emailAdmin, "12345"); err == nil {
		t.Error("password < 6 karakter harus ditolak")
	}
}

// Admin hasil seeder benar-benar bisa login lewat API.
func TestSeedAdmin_BisaLogin(t *testing.T) {
	pool := akunDB(t)
	if err := database.SeedAdmin(konteks(t), pool, emailAdmin, passwordUji); err != nil {
		t.Fatal(err)
	}
	app := akunApp(t, pool)

	code, resp := panggilAkun(t, app, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: emailAdmin, Password: passwordUji})
	if code != http.StatusOK {
		t.Fatalf("login admin seeder: status = %d", code)
	}
	var tok model.TokenResponse
	_ = json.Unmarshal(resp.Data, &tok)

	if code, _ := panggilAkun(t, app, http.MethodGet, "/api/users", tok.AccessToken, nil); code != http.StatusOK {
		t.Errorf("admin seeder harus bisa membuka /api/users, status = %d", code)
	}
}

// ===================== Tugas 2: akun nonaktif =====================

func TestNonaktifkan_TokenLamaMatiDanRefreshTerCabut(t *testing.T) {
	pool := akunDB(t)
	app := akunApp(t, pool)
	adminID := tambahUser(t, pool, emailAdmin, model.RoleAdmin, true)
	userID := tambahUser(t, pool, "budi@example.com", model.RolePengunjung, true)

	// Budi login dari dua perangkat.
	var loginBudi []model.TokenResponse
	for i := 0; i < 2; i++ {
		code, resp := panggilAkun(t, app, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: "budi@example.com", Password: passwordUji})
		if code != http.StatusOK {
			t.Fatalf("login budi: %d", code)
		}
		var tok model.TokenResponse
		_ = json.Unmarshal(resp.Data, &tok)
		loginBudi = append(loginBudi, tok)
	}
	if code, _ := panggilAkun(t, app, http.MethodGet, "/api/auth/me", loginBudi[0].AccessToken, nil); code != http.StatusOK {
		t.Fatalf("sebelum dinonaktifkan: status = %d", code)
	}

	admin := tokenAkun(t, adminID, emailAdmin, model.RoleAdmin)
	code, _ := panggilAkun(t, app, http.MethodPatch, fmt.Sprintf("/api/users/%d/status", userID), admin, map[string]any{"is_active": false})
	if code != http.StatusOK {
		t.Fatalf("menonaktifkan: status = %d", code)
	}

	// Access token lama langsung ditolak walau belum kedaluwarsa.
	code, resp := panggilAkun(t, app, http.MethodGet, "/api/auth/me", loginBudi[0].AccessToken, nil)
	if code != http.StatusForbidden || resp.Error == nil || resp.Error.Message != "akun dinonaktifkan" {
		t.Errorf("access token lama: %d %+v, mau 403 \"akun dinonaktifkan\"", code, resp.Error)
	}
	// Kedua refresh token tercabut.
	for i, tok := range loginBudi {
		if code, _ := panggilAkun(t, app, http.MethodPost, "/api/auth/refresh", "", model.RefreshTokenRequest{RefreshToken: tok.RefreshToken}); code != http.StatusUnauthorized {
			t.Errorf("refresh token perangkat %d: status = %d, mau 401", i+1, code)
		}
	}
	var aktif int
	_ = pool.QueryRow(konteks(t), `SELECT COUNT(*) FROM refresh_tokens WHERE user_id = $1 AND revoked_at IS NULL`, userID).Scan(&aktif)
	if aktif != 0 {
		t.Errorf("masih ada %d refresh token aktif", aktif)
	}

	// Diaktifkan lagi: bisa login lagi.
	if code, _ := panggilAkun(t, app, http.MethodPatch, fmt.Sprintf("/api/users/%d/status", userID), admin, map[string]any{"is_active": true}); code != http.StatusOK {
		t.Fatalf("mengaktifkan: status = %d", code)
	}
	if code, _ := panggilAkun(t, app, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: "budi@example.com", Password: passwordUji}); code != http.StatusOK {
		t.Errorf("login setelah diaktifkan: status = %d", code)
	}
}

// ===================== Tugas 3: admin terakhir =====================

// Dua admin dinonaktifkan/diturunkan BERSAMAAN: tepat satu yang boleh lolos, sisanya ditolak.
// Tanpa penguncian FOR UPDATE keduanya bisa lolos dan sistem tersisa nol admin.
func TestAdminTerakhir_Konkuren(t *testing.T) {
	pool := akunDB(t)
	app := akunApp(t, pool)
	ctx := konteks(t)

	aksi := map[string]func(id int64) (string, any){
		"nonaktifkan": func(id int64) (string, any) {
			return fmt.Sprintf("/api/users/%d/status", id), map[string]any{"is_active": false}
		},
		"turunkan role": func(id int64) (string, any) {
			return fmt.Sprintf("/api/users/%d/role", id), map[string]any{"role_id": roleID(t, pool, model.RolePetugas)}
		},
	}

	for nama, buat := range aksi {
		for putaran := 0; putaran < 15; putaran++ {
			if _, err := pool.Exec(ctx, `TRUNCATE users RESTART IDENTITY CASCADE`); err != nil {
				t.Fatal(err)
			}
			a := tambahUser(t, pool, "a@example.com", model.RoleAdmin, true)
			b := tambahUser(t, pool, "b@example.com", model.RoleAdmin, true)
			tokenA := tokenAkun(t, a, "a@example.com", model.RoleAdmin)
			tokenB := tokenAkun(t, b, "b@example.com", model.RoleAdmin)

			// A menonaktifkan/menurunkan B, B menonaktifkan/menurunkan A, serentak.
			hasil := make([]int, 2)
			var siap, selesai sync.WaitGroup
			mulai := make(chan struct{})
			siap.Add(2)
			selesai.Add(2)
			for i, c := range []struct {
				token  string
				target int64
			}{{tokenA, b}, {tokenB, a}} {
				go func() {
					defer selesai.Done()
					path, body := buat(c.target)
					siap.Done()
					<-mulai
					hasil[i], _ = func() (int, respAkun) {
						return panggilAkunGo(app, http.MethodPatch, path, c.token, body)
					}()
				}()
			}
			siap.Wait()
			close(mulai)
			selesai.Wait()

			// Tepat satu yang lolos. Yang kalah ditolak 409 (admin terakhir), atau 403 bila
			// akunnya sendiri sudah keburu dinonaktifkan oleh pemenang sebelum request-nya
			// melewati middleware.Auth. Keduanya benar; yang tidak boleh: dua-duanya 200.
			sukses, ditolak := 0, 0
			for _, h := range hasil {
				switch h {
				case http.StatusOK:
					sukses++
				case http.StatusConflict, http.StatusForbidden:
					ditolak++
				}
			}
			if sukses != 1 || ditolak != 1 {
				t.Fatalf("%s putaran %d: hasil %v, mau tepat satu 200 dan satu 409/403", nama, putaran, hasil)
			}
			if n := jumlahAdminAktif(t, pool); n != 1 {
				t.Fatalf("%s putaran %d: admin aktif = %d, mau 1", nama, putaran, n)
			}
		}
	}
}

func roleID(t *testing.T, pool *pgxpool.Pool, nama string) int64 {
	t.Helper()
	var id int64
	if err := pool.QueryRow(konteks(t), `SELECT id FROM roles WHERE nama = $1`, nama).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// panggilAkunGo versi tanpa *testing.T agar aman dipanggil dari goroutine.
func panggilAkunGo(app *fiber.App, method, path, token string, body any) (int, respAkun) {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := app.Test(req, -1)
	if err != nil {
		return 0, respAkun{}
	}
	defer resp.Body.Close()
	var out respAkun
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestAdminTerakhir_TunggalDitolakDanAdminLainMenyelamatkan(t *testing.T) {
	pool := akunDB(t)
	app := akunApp(t, pool)

	a := tambahUser(t, pool, "a@example.com", model.RoleAdmin, true)
	tokenA := tokenAkun(t, a, "a@example.com", model.RoleAdmin)
	petugas := roleID(t, pool, model.RolePetugas)

	if code, resp := panggilAkun(t, app, http.MethodPatch, fmt.Sprintf("/api/users/%d/role", a), tokenA, map[string]any{"role_id": petugas}); code != http.StatusConflict {
		t.Fatalf("turunkan admin tunggal: status = %d (%+v), mau 409", code, resp.Error)
	}
	if code, _ := panggilAkun(t, app, http.MethodPatch, fmt.Sprintf("/api/users/%d/status", a), tokenA, map[string]any{"is_active": false}); code != http.StatusConflict {
		t.Fatalf("nonaktifkan admin tunggal: status = %d, mau 409", code)
	}

	tambahUser(t, pool, "b@example.com", model.RoleAdmin, true)
	if code, _ := panggilAkun(t, app, http.MethodPatch, fmt.Sprintf("/api/users/%d/role", a), tokenA, map[string]any{"role_id": petugas}); code != http.StatusOK {
		t.Fatalf("turunkan admin ketika ada admin lain: status = %d, mau 200", code)
	}
	if n := jumlahAdminAktif(t, pool); n != 1 {
		t.Errorf("admin aktif = %d, mau 1", n)
	}
}

// ===================== Rotasi refresh token (lewat AccountTxManager) =====================

// Lima request serentak dengan refresh token yang sama: hanya satu yang boleh berhasil.
func TestRefresh_Serentak_HanyaSatuBerhasil(t *testing.T) {
	pool := akunDB(t)
	app := akunApp(t, pool)
	tambahUser(t, pool, "budi@example.com", model.RolePengunjung, true)

	_, resp := panggilAkun(t, app, http.MethodPost, "/api/auth/login", "", model.LoginRequest{Email: "budi@example.com", Password: passwordUji})
	var tok model.TokenResponse
	_ = json.Unmarshal(resp.Data, &tok)

	const n = 5
	hasil := make([]int, n)
	var wg sync.WaitGroup
	mulai := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-mulai
			hasil[i], _ = panggilAkunGo2(app, "/api/auth/refresh", model.RefreshTokenRequest{RefreshToken: tok.RefreshToken})
		}()
	}
	close(mulai)
	wg.Wait()

	sukses := 0
	for _, h := range hasil {
		if h == http.StatusOK {
			sukses++
		}
	}
	if sukses != 1 {
		t.Fatalf("hasil %v, mau tepat satu 200", hasil)
	}
}

func panggilAkunGo2(app *fiber.App, path string, body any) (int, respAkun) {
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, -1)
	if err != nil {
		return 0, respAkun{}
	}
	defer resp.Body.Close()
	var out respAkun
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// ===================== Daftar user (cursor) =====================

func TestUsersList_CursorPadaDatabaseSungguhan(t *testing.T) {
	pool := akunDB(t)
	app := akunApp(t, pool)
	adminID := tambahUser(t, pool, emailAdmin, model.RoleAdmin, true)
	for i := 1; i <= 4; i++ {
		tambahUser(t, pool, fmt.Sprintf("u%d@example.com", i), model.RolePengunjung, true)
	}
	admin := tokenAkun(t, adminID, emailAdmin, model.RoleAdmin)

	var semua []model.UserResponse
	cursor := ""
	for halaman := 0; halaman < 5; halaman++ {
		path := "/api/users?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		code, resp := panggilAkun(t, app, http.MethodGet, path, admin, nil)
		if code != http.StatusOK {
			t.Fatalf("halaman %d: status = %d", halaman+1, code)
		}
		var items []model.UserResponse
		_ = json.Unmarshal(resp.Data, &items)
		semua = append(semua, items...)
		if cursor = resp.Meta.NextCursor; cursor == "" {
			break
		}
	}
	if len(semua) != 5 {
		t.Fatalf("total user dari semua halaman = %d, mau 5", len(semua))
	}
	for i := 1; i < len(semua); i++ {
		if semua[i].ID <= semua[i-1].ID {
			t.Errorf("urutan/duplikat salah: %v", semua)
		}
	}
}

// ===================== Bonus: RBAC dari tabel role_permissions =====================

func TestRBAC_MembacaTabelRolePermissions(t *testing.T) {
	pool := akunDB(t)
	ctx := konteks(t)
	roles := repository.NewRoleRepository(pool)
	t.Cleanup(func() { _ = middleware.LoadPermissions(context.Background(), staticLoader{}) })

	if err := middleware.LoadPermissions(ctx, roles); err != nil {
		t.Fatalf("LoadPermissions: %v", err)
	}
	app := akunApp(t, pool)
	adminID := tambahUser(t, pool, emailAdmin, model.RoleAdmin, true)
	admin := tokenAkun(t, adminID, emailAdmin, model.RoleAdmin)

	if code, _ := panggilAkun(t, app, http.MethodGet, "/api/users", admin, nil); code != http.StatusOK {
		t.Fatalf("admin dengan user:manage: status = %d, mau 200", code)
	}

	// Cabut user:manage dari role admin di DATABASE, muat ulang: harus langsung berlaku.
	if _, err := pool.Exec(ctx, `
		DELETE FROM role_permissions
		WHERE role_id = (SELECT id FROM roles WHERE nama = 'admin')
		  AND permission_id = (SELECT id FROM permissions WHERE nama = 'user:manage')`); err != nil {
		t.Fatal(err)
	}
	if err := middleware.LoadPermissions(ctx, roles); err != nil {
		t.Fatal(err)
	}
	if code, _ := panggilAkun(t, app, http.MethodGet, "/api/users", admin, nil); code != http.StatusForbidden {
		t.Errorf("setelah izin dicabut di tabel: status = %d, mau 403", code)
	}
}

// staticLoader mengembalikan matriks bawaan; dipakai membersihkan state global setelah test.
type staticLoader struct{}

func (staticLoader) LoadRolePermissions(context.Context) (map[string][]string, error) {
	return map[string][]string{
		model.RoleAdmin:      {model.PermissionUserManage, model.PermissionLayananManage, model.PermissionLoketManage, model.PermissionLoketOperate, model.PermissionAntreanRead, model.PermissionStatistikRead, model.PermissionNotifikasiReadOwn},
		model.RolePetugas:    {model.PermissionLoketOperate, model.PermissionAntreanRead, model.PermissionStatistikRead, model.PermissionNotifikasiReadOwn},
		model.RolePengunjung: {model.PermissionTiketCreate, model.PermissionTiketReadOwn, model.PermissionAntreanRead, model.PermissionNotifikasiReadOwn},
	}, nil
}
