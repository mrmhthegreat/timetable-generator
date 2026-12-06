package server

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
)

func TestRateLimit(t *testing.T) {
	app := fiber.New()
	app.Use(rateLimit(3, time.Minute))
	app.Get("/*", func(c *fiber.Ctx) error { return c.SendString("ok") })
	for i := 1; i <= 5; i++ {
		resp, err := app.Test(httptest.NewRequest("GET", "/", nil))
		if err != nil {
			t.Fatal(err)
		}
		want := 200
		if i > 3 {
			want = 429
		}
		if resp.StatusCode != want {
			t.Fatalf("request %d: got %d, want %d", i, resp.StatusCode, want)
		}
	}
	resp, _ := app.Test(httptest.NewRequest("GET", "/health", nil))
	if resp.StatusCode != 200 {
		t.Fatalf("/health must never be limited, got %d", resp.StatusCode)
	}
}
