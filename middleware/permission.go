package middleware

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/helper"
)

// defaultRolePermissions adalah matriks hak akses cadangan (sama dengan yang ditanam seeder).
// Dipakai HANYA bila LoadPermissions belum dipanggil, misalnya pada unit test yang tidak
// memakai database. Pada aplikasi yang berjalan, main.go memanggil LoadPermissions sehingga
// sumber kebenarannya adalah tabel role_permissions.
var defaultRolePermissions = map[string]map[string]bool{
	model.RoleAdmin: {
		model.PermissionUserManage:        true,
		model.PermissionLayananManage:     true,
		model.PermissionLoketManage:       true,
		model.PermissionLoketOperate:      true,
		model.PermissionAntreanRead:       true,
		model.PermissionStatistikRead:     true,
		model.PermissionNotifikasiReadOwn: true,
	},
	model.RolePetugas: {
		model.PermissionLoketOperate:      true,
		model.PermissionAntreanRead:       true,
		model.PermissionStatistikRead:     true,
		model.PermissionNotifikasiReadOwn: true,
	},
	model.RolePengunjung: {
		model.PermissionTiketCreate:       true,
		model.PermissionTiketReadOwn:      true,
		model.PermissionAntreanRead:       true,
		model.PermissionNotifikasiReadOwn: true,
	},
}

// permissionTable menyimpan hak akses yang dimuat dari database (role -> permission -> true).
// Disimpan lewat atomic.Pointer supaya aman dibaca banyak request sambil sewaktu-waktu dimuat ulang.
var permissionTable atomic.Pointer[map[string]map[string]bool]

// PermissionLoader membaca hak akses seluruh role dari penyimpanan (tabel role_permissions).
// Diimplementasikan oleh repository.RoleRepository.
type PermissionLoader interface {
	LoadRolePermissions(ctx context.Context) (map[string][]string, error)
}

// LoadPermissions memuat hak akses dari database dan menjadikannya acuan RequirePermission.
// Panggil sekali saat start, SETELAH seeder role dan permission selesai.
// Memanggilnya lagi akan menggantikan tabel yang lama (berguna untuk memuat ulang).
//
// Mengembalikan error bila pemuatan gagal atau hasilnya kosong (tanpa baris sama sekali
// berarti seluruh akses akan ditolak, hampir pasti seeder belum berjalan).
func LoadPermissions(ctx context.Context, loader PermissionLoader) error {
	rows, err := loader.LoadRolePermissions(ctx)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return errors.New("tabel role_permissions kosong, jalankan seeder role dan permission lebih dulu")
	}

	table := make(map[string]map[string]bool, len(rows))
	for role, perms := range rows {
		set := make(map[string]bool, len(perms))
		for _, p := range perms {
			set[p] = true
		}
		table[role] = set
	}
	permissionTable.Store(&table)

	return nil
}

// RequirePermission adalah middleware untuk memeriksa apakah role pengguna memiliki hak akses (permission) yang diminta.
// Middleware ini mengandalkan data role yang telah disimpan ke ctx.Locals("role") oleh middleware Auth sebelumnya.
// Hak akses dibaca dari tabel role_permissions (lihat LoadPermissions).
func RequirePermission(permission string) fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		roleVal := ctx.Locals("role")
		if roleVal == nil {
			return helper.Forbidden("akses ditolak: role tidak ditemukan")
		}

		role, ok := roleVal.(string)
		if !ok || role == "" {
			return helper.Forbidden("akses ditolak: format role tidak valid")
		}

		table := defaultRolePermissions
		if loaded := permissionTable.Load(); loaded != nil {
			table = *loaded
		}

		permissions, exists := table[role]
		if !exists {
			return helper.Forbidden("akses ditolak: role tidak dikenali")
		}

		if !permissions[permission] {
			return helper.Forbidden("akses ditolak: Anda tidak memiliki izin untuk tindakan ini")
		}

		return ctx.Next()
	}
}
