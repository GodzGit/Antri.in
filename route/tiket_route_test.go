package route_test

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/route"
)

func TestTiketRoutes_PermissionBaca(t *testing.T) {
	cases := []struct {
		path string
		mau  string
	}{
		{"/api/tiket/saya", model.PermissionTiketReadOwn},
		{"/api/tiket/1", model.PermissionAntreanRead},
	}

	for _, c := range cases {
		var diminta string
		can := func(permission string) fiber.Handler {
			return func(ctx *fiber.Ctx) error {
				diminta = permission
				return ctx.SendStatus(fiber.StatusOK)
			}
		}

		app := fiber.New()
		route.RegisterTiketRoutes(app.Group("/api"),
			service.NewTiketService(nil, nil, nil, nil),
			func(ctx *fiber.Ctx) error { return ctx.Next() }, can)

		resp, err := app.Test(httptest.NewRequest("GET", c.path, nil), -1)
		if err != nil {
			t.Fatalf("%s: request gagal: %v", c.path, err)
		}
		resp.Body.Close()

		if diminta != c.mau {
			t.Errorf("%s: permission = %q, mau %q", c.path, diminta, c.mau)
		}
	}
}
