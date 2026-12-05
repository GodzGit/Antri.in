package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"sort"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/config"
	"github.com/GodzGit/Antri.in/helper"
	"github.com/GodzGit/Antri.in/middleware"
	"github.com/GodzGit/Antri.in/route"
)

// File ini berisi fake dan alat bantu untuk test auth dan user (auth_service_test.go dan
// user_service_test.go). Seluruh data disimpan di memory; tidak ada database sungguhan.
// Perilaku transaksi dan penguncian diuji terhadap PostgreSQL di tests/integration/auth_test.go.

const (
	akunSecret    = "rahasia-uji-minimal-32-karakter-panjangnya"
	akunPassword  = "rahasia123"
	idAdmin       = 1 // admin aktif
	idPetugas     = 2 // petugas aktif
	idPengunjung  = 3 // pengunjung aktif
	idNonaktif    = 4 // pengunjung nonaktif
	roleAdminID   = 1
	rolePetugasID = 2
	roleUmumID    = 3
)

// akunDB adalah "database" in-memory yang dipakai bersama oleh seluruh fake repository.
type akunDB struct {
	roles  map[int64]*model.Role
	users  map[int64]*model.User
	tokens map[string]*model.RefreshToken

	nextUserID  int64
	nextTokenID int64

	// failOn memaksa method dengan nama tertentu mengembalikan error (untuk menguji jalur gagal).
	failOn map[string]error
}

func (d *akunDB) fail(nama string) error { return d.failOn[nama] }

func (d *akunDB) detail(u *model.User) *model.UserResponse {
	r := d.roles[u.RoleID]
	return &model.UserResponse{
		ID: u.ID, Nama: u.Nama, Email: u.Email, RoleID: u.RoleID, RoleName: r.Nama,
		IsActive: u.IsActive, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt,
	}
}

func (d *akunDB) tambahUser(id int64, nama, email string, roleID int64, aktif bool) *model.User {
	hash, _ := bcrypt.GenerateFromPassword([]byte(akunPassword), bcrypt.MinCost)
	u := &model.User{
		ID: id, Nama: nama, Email: email, PasswordHash: string(hash), RoleID: roleID,
		IsActive: aktif, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	d.users[id] = u
	if id >= d.nextUserID {
		d.nextUserID = id + 1
	}
	return u
}

func (d *akunDB) tambahToken(userID int64, mentah string, berlaku time.Duration) *model.RefreshToken {
	hash := helper.HashToken(mentah)
	d.nextTokenID++
	tk := &model.RefreshToken{
		ID: d.nextTokenID, UserID: userID, TokenHash: hash,
		ExpiresAt: time.Now().Add(berlaku), CreatedAt: time.Now(),
	}
	d.tokens[hash] = tk
	return tk
}

func (d *akunDB) aktifToken(userID int64) int {
	n := 0
	for _, tk := range d.tokens {
		if tk.UserID == userID && tk.RevokedAt == nil {
			n++
		}
	}
	return n
}

// ---------- UserStore ----------

type akunUserRepo struct{ db *akunDB }

func (r akunUserRepo) FindAll(_ context.Context, cursorID int64, limit int) ([]model.UserResponse, error) {
	if err := r.db.fail("FindAll"); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(r.db.users))
	for id := range r.db.users {
		if id > cursorID {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	var out []model.UserResponse
	for _, id := range ids {
		out = append(out, *r.db.detail(r.db.users[id]))
		if len(out) == limit+1 {
			break
		}
	}
	return out, nil
}

func (r akunUserRepo) FindByEmail(_ context.Context, email string) (*model.User, error) {
	if err := r.db.fail("FindByEmail"); err != nil {
		return nil, err
	}
	for _, u := range r.db.users {
		if u.Email == email {
			cp := *u
			return &cp, nil
		}
	}
	return nil, nil
}

func (r akunUserRepo) FindByID(_ context.Context, id int64) (*model.User, error) {
	if u, ok := r.db.users[id]; ok {
		cp := *u
		return &cp, nil
	}
	return nil, nil
}

func (r akunUserRepo) FindDetailByID(_ context.Context, id int64) (*model.UserResponse, error) {
	if err := r.db.fail("FindDetailByID"); err != nil {
		return nil, err
	}
	if u, ok := r.db.users[id]; ok {
		return r.db.detail(u), nil
	}
	return nil, nil
}

func (r akunUserRepo) ExistsByEmail(_ context.Context, email string) (bool, error) {
	if err := r.db.fail("ExistsByEmail"); err != nil {
		return false, err
	}
	for _, u := range r.db.users {
		if u.Email == email {
			return true, nil
		}
	}
	return false, nil
}

func (r akunUserRepo) Create(_ context.Context, u *model.User) error {
	if err := r.db.fail("CreateUser"); err != nil {
		return err
	}
	u.ID = r.db.nextUserID
	r.db.nextUserID++
	u.CreatedAt, u.UpdatedAt = time.Now(), time.Now()
	cp := *u
	r.db.users[u.ID] = &cp
	return nil
}

// IsActive membuat akunUserRepo juga memenuhi middleware.StatusChecker.
func (r akunUserRepo) IsActive(_ context.Context, id int64) (bool, error) {
	if err := r.db.fail("IsActive"); err != nil {
		return false, err
	}
	u, ok := r.db.users[id]
	if !ok {
		return false, fmt.Errorf("gagal memeriksa status akun: %w", pgx.ErrNoRows)
	}
	return u.IsActive, nil
}

// ---------- RoleStore ----------

type akunRoleRepo struct{ db *akunDB }

func (r akunRoleRepo) FindByID(_ context.Context, id int64) (*model.Role, error) {
	if role, ok := r.db.roles[id]; ok {
		cp := *role
		return &cp, nil
	}
	return nil, nil
}

func (r akunRoleRepo) FindByName(_ context.Context, nama string) (*model.Role, error) {
	for _, role := range r.db.roles {
		if role.Nama == nama {
			cp := *role
			return &cp, nil
		}
	}
	return nil, nil
}

// ---------- TokenStore ----------

type akunTokenRepo struct{ db *akunDB }

func (r akunTokenRepo) Create(_ context.Context, tk *model.RefreshToken) error {
	return r.db.createToken(tk)
}

func (r akunTokenRepo) FindByHash(_ context.Context, hash string) (*model.RefreshToken, error) {
	if err := r.db.fail("FindByHash"); err != nil {
		return nil, err
	}
	if tk, ok := r.db.tokens[hash]; ok {
		cp := *tk
		return &cp, nil
	}
	return nil, nil
}

func (r akunTokenRepo) Revoke(_ context.Context, hash string) error { return r.db.revokeToken(hash) }

func (d *akunDB) createToken(tk *model.RefreshToken) error {
	if err := d.fail("CreateToken"); err != nil {
		return err
	}
	d.nextTokenID++
	cp := *tk
	cp.ID = d.nextTokenID
	cp.CreatedAt = time.Now()
	d.tokens[tk.TokenHash] = &cp
	tk.ID = cp.ID
	return nil
}

func (d *akunDB) revokeToken(hash string) error {
	if err := d.fail("RevokeToken"); err != nil {
		return err
	}
	tk, ok := d.tokens[hash]
	if !ok || tk.RevokedAt != nil {
		return pgx.ErrNoRows
	}
	now := time.Now()
	tk.RevokedAt = &now
	return nil
}

// ---------- AccountTxRunner + repository.AccountTx ----------

// akunTx menjalankan fn "dalam transaksi": bila fn gagal, seluruh perubahan dibatalkan
// (snapshot dikembalikan), meniru ROLLBACK.
type akunTx struct{ db *akunDB }

func (a akunTx) InTx(_ context.Context, fn func(repository.AccountTx) error) error {
	users := make(map[int64]model.User, len(a.db.users))
	for id, u := range a.db.users {
		users[id] = *u
	}
	tokens := make(map[string]model.RefreshToken, len(a.db.tokens))
	for h, tk := range a.db.tokens {
		tokens[h] = *tk
	}

	err := fn(akunScope{a.db})
	if err != nil {
		a.db.users = make(map[int64]*model.User, len(users))
		for id, u := range users {
			cp := u
			a.db.users[id] = &cp
		}
		a.db.tokens = make(map[string]*model.RefreshToken, len(tokens))
		for h, tk := range tokens {
			cp := tk
			a.db.tokens[h] = &cp
		}
	}
	return err
}

type akunScope struct{ db *akunDB }

func (s akunScope) FindTokenByHashForUpdate(ctx context.Context, hash string) (*model.RefreshToken, error) {
	return akunTokenRepo{s.db}.FindByHash(ctx, hash)
}
func (s akunScope) RevokeToken(_ context.Context, hash string) error { return s.db.revokeToken(hash) }
func (s akunScope) CreateToken(_ context.Context, tk *model.RefreshToken) error {
	return s.db.createToken(tk)
}
func (s akunScope) RevokeAllTokensByUserID(_ context.Context, userID int64) error {
	if err := s.db.fail("RevokeAllTokensByUserID"); err != nil {
		return err
	}
	now := time.Now()
	for _, tk := range s.db.tokens {
		if tk.UserID == userID && tk.RevokedAt == nil {
			tk.RevokedAt = &now
		}
	}
	return nil
}
func (s akunScope) LockActiveAdmins(_ context.Context) ([]int64, error) {
	var ids []int64
	for id, u := range s.db.users {
		if u.RoleID == roleAdminID && u.IsActive {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids, nil
}
func (s akunScope) FindUserDetailByID(ctx context.Context, id int64) (*model.UserResponse, error) {
	return akunUserRepo{s.db}.FindDetailByID(ctx, id)
}
func (s akunScope) UpdateUserRole(_ context.Context, id, roleID int64) error {
	u, ok := s.db.users[id]
	if !ok {
		return pgx.ErrNoRows
	}
	u.RoleID = roleID
	return nil
}
func (s akunScope) UpdateUserStatus(_ context.Context, id int64, aktif bool) error {
	if err := s.db.fail("UpdateUserStatus"); err != nil {
		return err
	}
	u, ok := s.db.users[id]
	if !ok {
		return pgx.ErrNoRows
	}
	u.IsActive = aktif
	return nil
}

// ---------- Harness HTTP ----------

type akunResp struct {
	Success bool            `json:"success"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
	Meta    struct {
		NextCursor string `json:"next_cursor"`
		Limit      int    `json:"limit"`
	} `json:"meta"`
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

type akunEnv struct {
	app *fiber.App
	db  *akunDB
}

// newAkunEnv menyusun aplikasi dengan route, middleware.Auth (termasuk pemeriksaan status akun),
// dan RequirePermission yang sama seperti production. Hanya repository yang diganti fake.
//
// Data awal: roles admin(1)/petugas(2)/pengunjung(3) dan empat user:
//
//	1 admin@example.com (admin, aktif)     2 petugas@example.com (petugas, aktif)
//	3 umum@example.com (pengunjung, aktif) 4 nonaktif@example.com (pengunjung, nonaktif)
//
// Password semuanya akunPassword.
func newAkunEnv(t *testing.T) *akunEnv {
	t.Helper()

	db := &akunDB{
		roles: map[int64]*model.Role{
			roleAdminID:   {ID: roleAdminID, Nama: model.RoleAdmin},
			rolePetugasID: {ID: rolePetugasID, Nama: model.RolePetugas},
			roleUmumID:    {ID: roleUmumID, Nama: model.RolePengunjung},
		},
		users:      map[int64]*model.User{},
		tokens:     map[string]*model.RefreshToken{},
		nextUserID: 1,
		failOn:     map[string]error{},
	}
	db.tambahUser(idAdmin, "Admin", "admin@example.com", roleAdminID, true)
	db.tambahUser(idPetugas, "Petugas", "petugas@example.com", rolePetugasID, true)
	db.tambahUser(idPengunjung, "Umum", "umum@example.com", roleUmumID, true)
	db.tambahUser(idNonaktif, "Nonaktif", "nonaktif@example.com", roleUmumID, false)

	users, roles, tokens, tx := akunUserRepo{db}, akunRoleRepo{db}, akunTokenRepo{db}, akunTx{db}
	cfg := config.JWTConfig{Secret: akunSecret, AccessTTL: 15 * time.Minute, RefreshTTL: 24 * time.Hour}

	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	api := app.Group("/api")
	auth := middleware.Auth(akunSecret, users)
	route.RegisterAuthRoutes(api, service.NewAuthService(users, roles, tokens, tx, cfg), auth)
	route.RegisterUserRoutes(api, service.NewUserService(users, roles, tx), auth)

	return &akunEnv{app: app, db: db}
}

// token membuat access token yang sah untuk user (tanpa lewat login).
func (e *akunEnv) token(t *testing.T, userID int64) string {
	t.Helper()
	u := e.db.users[userID]
	tok, err := helper.GenerateAccessToken(u.ID, u.Email, e.db.roles[u.RoleID].Nama, akunSecret, time.Hour)
	if err != nil {
		t.Fatalf("membuat token uji: %v", err)
	}
	return tok
}

// do mengirim request ke aplikasi tanpa membuka port. body boleh struct/map (di-JSON-kan),
// string (dikirim apa adanya), atau nil. token kosong berarti tanpa header Authorization.
func (e *akunEnv) do(t *testing.T, method, path, token string, body any) (int, akunResp) {
	t.Helper()

	var raw []byte
	switch b := body.(type) {
	case nil:
	case string:
		raw = []byte(b)
	default:
		var err error
		if raw, err = json.Marshal(b); err != nil {
			t.Fatalf("encode body: %v", err)
		}
	}

	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := e.app.Test(req, -1)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()

	var out akunResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("%s %s: response bukan JSON: %v", method, path, err)
	}
	return resp.StatusCode, out
}

func (r akunResp) kode() string {
	if r.Error == nil {
		return ""
	}
	return r.Error.Code
}

func (r akunResp) pesan() string {
	if r.Error == nil {
		return ""
	}
	return r.Error.Message
}

func akunDecode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("decode data: %v (%s)", err, raw)
	}
	return v
}
