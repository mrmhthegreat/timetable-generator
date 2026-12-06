package server

import (
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
)

// rateLimit allows each client address at most limit requests per window. It uses a
// plain fixed window kept in memory, so it needs no extra dependencies.
// /health is never limited, so monitoring keeps working.
func rateLimit(limit int, window time.Duration) fiber.Handler {
	type bucket struct {
		start time.Time
		n     int
	}
	var (
		mu      sync.Mutex
		buckets = map[string]*bucket{}
		swept   = time.Now()
	)
	return func(c *fiber.Ctx) error {
		if c.Path() == "/health" {
			return c.Next()
		}
		ip, now := c.IP(), time.Now()
		mu.Lock()
		if now.Sub(swept) > window { // forget addresses that have gone quiet
			for k, b := range buckets {
				if now.Sub(b.start) > window {
					delete(buckets, k)
				}
			}
			swept = now
		}
		b := buckets[ip]
		if b == nil || now.Sub(b.start) > window {
			b = &bucket{start: now}
			buckets[ip] = b
		}
		b.n++
		over := b.n > limit
		retry := int(window.Seconds() - now.Sub(b.start).Seconds())
		mu.Unlock()
		if over {
			if retry < 1 {
				retry = 1
			}
			c.Set("Retry-After", itoa(retry))
			return c.Status(fiber.StatusTooManyRequests).SendString("Too many requests. Please slow down and try again in a minute.")
		}
		return c.Next()
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
