package redis_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/redis"
	mini "github.com/alicebob/miniredis/v2"
	native "github.com/redis/go-redis/v9"
)

func enabled(addr string) redis.Config {
	c := redis.DefaultConfig()
	c.Enabled = true
	c.Addr = addr
	return c
}
func TestClientLifecycleAndNative(t *testing.T) {
	server := mini.RunT(t)
	c := enabled(server.Addr())
	client, e := redis.Open(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	if e := client.Raw().Set(context.Background(), "owned-key", "value", time.Minute).Err(); e != nil {
		t.Fatal(e)
	}
	v, e := server.Get("owned-key")
	if e != nil || v != "value" {
		t.Fatal("native commands not exposed")
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() { _ = client.Ping(context.Background()) })
	}
	wg.Wait()
	if e := client.Close(); e != nil {
		t.Fatal(e)
	}
	if e := client.Close(); e != nil {
		t.Fatal(e)
	}
	if e := client.Ping(context.Background()); !errors.Is(e, redis.ErrClosed) {
		t.Fatal(e)
	}
}
func TestDisabledValidationAndAuthFailure(t *testing.T) {
	if c, e := redis.Open(context.Background(), redis.Config{}); c != nil || !errors.Is(e, redis.ErrDisabled) {
		t.Fatal("disabled created client")
	}
	server := mini.RunT(t)
	server.RequireAuth("correct")
	c := enabled(server.Addr())
	c.Password = "hidden-password"
	c.MinIdleConns = 1
	c.MaxRetries = 0
	if client, err := redis.Open(t.Context(), c); client != nil || !native.HasErrorPrefix(err, "WRONGPASS") || strings.Contains(err.Error(), "hidden-password") {
		t.Fatalf("expected redacted authentication failure, got %v", err)
	}
	for _, format := range []string{"%v", "%+v", "%#v"} {
		if strings.Contains(fmt.Sprintf(format, c), "hidden-password") {
			t.Fatal("password leaked")
		}
	}
	for i := range 7 {
		bad := enabled(server.Addr())
		switch i {
		case 0:
			bad.Mode = "cluster"
		case 1:
			bad.Addr = "no-port"
		case 2:
			bad.DB = -1
		case 3:
			bad.PoolSize = 0
		case 4:
			bad.MinIdleConns = 100
		case 5:
			bad.DialTimeout = "0s"
		case 6:
			bad.MaxRetries = 11
		}
		if bad.Validate() == nil {
			t.Fatal("invalid config accepted")
		}
	}
}

func TestPoolSizeMustFitNativePool(t *testing.T) {
	if strconv.IntSize == 32 {
		t.Skip("int cannot exceed the native pool limit on 32-bit builds")
	}
	c := enabled("127.0.0.1:6379")
	c.PoolSize = math.MaxInt32
	c.PoolSize++
	if client, err := redis.Open(t.Context(), c); client != nil || err == nil || !strings.Contains(err.Error(), "pool_size") {
		t.Fatalf("expected pool_size validation error, got %v", err)
	}
}
func TestCanceledAndLazyPing(t *testing.T) {
	server := mini.RunT(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := redis.Open(ctx, enabled(server.Addr())); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	c := enabled(server.Addr())
	c.PingOnStart = false
	client, e := redis.Open(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	if server.TotalConnectionCount() != 0 {
		t.Fatal("lazy client connected on construction")
	}
	if e := client.Ping(context.Background()); e != nil {
		t.Fatal(e)
	}
}
func TestRedisIntegration(t *testing.T) {
	addr := os.Getenv("FORGE_TEST_REDIS_ADDR")
	if addr == "" {
		t.Skip("set FORGE_TEST_REDIS_ADDR for real Redis integration")
	}
	c := enabled(addr)
	client, e := redis.Open(context.Background(), c)
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	}()
	if e := client.Ping(context.Background()); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	key := fmt.Sprintf("forge-integration:%d", time.Now().UnixNano())
	if e := client.Raw().Set(ctx, key, "ok", time.Minute).Err(); e != nil {
		t.Fatal("native SET failed")
	}
	if value, e := client.Raw().Get(ctx, key).Result(); e != nil || value != "ok" {
		t.Fatal("native GET failed")
	}
	if e := client.Raw().Del(ctx, key).Err(); e != nil {
		t.Fatal("native DEL failed")
	}
	if e := client.Close(); e != nil {
		t.Fatal(e)
	}
}
