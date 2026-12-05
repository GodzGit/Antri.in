package middleware

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/model"
)

type fakeLoader struct {
	rows map[string][]string
	err  error
}

func (f fakeLoader) LoadRolePermissions(context.Context) (map[string][]string, error) {
	return f.rows, f.err
}

func appIzin(role string, permission string) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: ErrorHandler()})
	app.Get("/x", func(c *fiber.Ctx) error {
		if role != "" {
			c.Locals("role", role)
		}
		return c.Next()
	}, RequirePermission(permission), func(c *fiber.Ctx) error { return c.SendStatus(http.StatusNoContent) })
	return app
}

func status(t *testing.T, app *fiber.App) int {
	t.Helper()
	resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/x", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// Tanpa LoadPermissions, matriks cadangan dipakai.
func TestRequirePermission_CadanganBilaBelumDimuat(t *testing.T) {
	permissionTable.Store(nil)

	if got := status(t, appIzin(model.RoleAdmin, model.PermissionUserManage)); got != http.StatusNoContent {
		t.Errorf("admin user:manage = %d, mau 204", got)
	}
	if got := status(t, appIzin(model.RolePengunjung, model.PermissionUserManage)); got != http.StatusForbidden {
		t.Errorf("pengunjung user:manage = %d, mau 403", got)
	}
}

// Setelah LoadPermissions, TABEL DATABASE yang menentukan, bukan matriks cadangan.
func TestRequirePermission_MembacaDariTabel(t *testing.T) {
	t.Cleanup(func() { permissionTable.Store(nil) })

	// Sengaja berbeda dari matriks cadangan: pengunjung diberi user:manage, admin dicabut.
	err := LoadPermissions(context.Background(), fakeLoader{rows: map[string][]string{
		model.RolePengunjung: {model.PermissionUserManage},
		model.RoleAdmin:      {model.PermissionAntreanRead},
	}})
	if err != nil {
		t.Fatalf("LoadPermissions: %v", err)
	}

	if got := status(t, appIzin(model.RolePengunjung, model.PermissionUserManage)); got != http.StatusNoContent {
		t.Errorf("pengunjung user:manage = %d, mau 204 (dari tabel)", got)
	}
	if got := status(t, appIzin(model.RoleAdmin, model.PermissionUserManage)); got != http.StatusForbidden {
		t.Errorf("admin user:manage = %d, mau 403 (tidak ada di tabel)", got)
	}
	if got := status(t, appIzin(model.RolePetugas, model.PermissionAntreanRead)); got != http.StatusForbidden {
		t.Errorf("role tidak ada di tabel = %d, mau 403", got)
	}
}

func TestRequirePermission_TanpaRole(t *testing.T) {
	permissionTable.Store(nil)
	if got := status(t, appIzin("", model.PermissionAntreanRead)); got != http.StatusForbidden {
		t.Errorf("tanpa role = %d, mau 403", got)
	}
}

func TestLoadPermissions_Error(t *testing.T) {
	t.Cleanup(func() { permissionTable.Store(nil) })
	permissionTable.Store(nil)

	if err := LoadPermissions(context.Background(), fakeLoader{err: errors.New("db mati")}); err == nil {
		t.Error("error dari loader harus diteruskan")
	}
	if err := LoadPermissions(context.Background(), fakeLoader{rows: map[string][]string{}}); err == nil {
		t.Error("tabel kosong harus dianggap error")
	}
	if permissionTable.Load() != nil {
		t.Error("kegagalan memuat tidak boleh mengubah tabel yang aktif")
	}
}
