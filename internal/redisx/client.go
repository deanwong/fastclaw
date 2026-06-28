package redisx

import (
	"crypto/tls"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Client = redis.UniversalClient

type Mode string

const (
	ModeStandalone Mode = "standalone"
	ModeSentinel   Mode = "sentinel"
	ModeCluster    Mode = "cluster"
)

type Config struct {
	Mode            Mode
	Addr            string
	Addrs           []string
	MasterName      string
	Username        string
	Password        string
	DB              int
	TLS             bool
	ClientName      string
	PoolSize        int
	MaxRetries      int
	DialTimeout     time.Duration
	ReadTimeout     time.Duration
	WriteTimeout    time.Duration
	ConnMaxIdleTime time.Duration
	ConnMaxLifetime time.Duration
}

func ParseRedisURL(raw string) (Config, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Config{}, fmt.Errorf("redis url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Config{}, err
	}
	if u.Scheme != "redis" && u.Scheme != "rediss" {
		return Config{}, fmt.Errorf("unsupported redis scheme %q", u.Scheme)
	}
	cfg := Config{Mode: ModeStandalone}
	if u.Scheme == "rediss" {
		cfg.TLS = true
	}
	host := strings.TrimSpace(u.Host)
	if host != "" {
		cfg.Addr = host
		cfg.Addrs = []string{host}
	}
	if u.User != nil {
		cfg.Username = u.User.Username()
		cfg.Password, _ = u.User.Password()
	}
	if p := strings.TrimPrefix(u.Path, "/"); p != "" {
		if db, ok := parseInt(p); ok {
			cfg.DB = db
		}
	}
	q := u.Query()
	switch strings.ToLower(strings.TrimSpace(q.Get("mode"))) {
	case "", "standalone":
		cfg.Mode = ModeStandalone
	case "cluster":
		cfg.Mode = ModeCluster
	case "sentinel":
		cfg.Mode = ModeSentinel
	default:
		return Config{}, fmt.Errorf("unsupported redis mode %q", q.Get("mode"))
	}
	if v := strings.TrimSpace(q.Get("addr")); v != "" {
		cfg.Addr = v
		cfg.Addrs = []string{v}
	}
	if v := strings.TrimSpace(q.Get("addrs")); v != "" {
		cfg.Addrs = splitAddrs(v)
	}
	if v := strings.TrimSpace(q.Get("master")); v != "" {
		cfg.MasterName = v
	}
	if v := strings.TrimSpace(q.Get("username")); v != "" {
		cfg.Username = v
	}
	if v := strings.TrimSpace(q.Get("password")); v != "" {
		cfg.Password = v
	}
	if v := strings.TrimSpace(q.Get("clientName")); v != "" {
		cfg.ClientName = v
	}
	if v := strings.TrimSpace(q.Get("db")); v != "" {
		db, err := strconv.Atoi(v)
		if err != nil || db < 0 {
			return Config{}, fmt.Errorf("invalid redis db %q", v)
		}
		cfg.DB = db
	}
	if v := strings.TrimSpace(q.Get("poolSize")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return Config{}, fmt.Errorf("invalid redis poolSize %q", v)
		}
		cfg.PoolSize = n
	}
	if v := strings.TrimSpace(q.Get("maxRetries")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid redis maxRetries %q", v)
		}
		cfg.MaxRetries = n
	}
	return cfg, nil
}

func NewUniversalClient(cfg Config) (redis.UniversalClient, error) {
	opts := &redis.UniversalOptions{}
	if cfg.Mode == "" {
		cfg.Mode = ModeStandalone
	}
	switch cfg.Mode {
	case ModeStandalone:
		if cfg.Addr != "" {
			opts.Addrs = []string{cfg.Addr}
		} else if len(cfg.Addrs) > 0 {
			opts.Addrs = cfg.Addrs[:1]
		}
		if len(opts.Addrs) == 0 {
			return nil, fmt.Errorf("standalone mode requires redis addr")
		}
		if cfg.DB != 0 {
			opts.DB = cfg.DB
		}
	case ModeSentinel:
		if len(cfg.Addrs) == 0 || cfg.MasterName == "" {
			return nil, fmt.Errorf("sentinel mode requires master name and sentinel addrs")
		}
		opts.MasterName = cfg.MasterName
		opts.Addrs = append([]string(nil), cfg.Addrs...)
		opts.DB = cfg.DB
	case ModeCluster:
		if len(cfg.Addrs) == 0 {
			return nil, fmt.Errorf("cluster mode requires cluster addrs")
		}
		if cfg.DB != 0 {
			return nil, fmt.Errorf("cluster mode does not support redis db selection")
		}
		opts.Addrs = append([]string(nil), cfg.Addrs...)
	default:
		return nil, fmt.Errorf("unsupported redis mode %q", cfg.Mode)
	}
	opts.Username = cfg.Username
	opts.Password = cfg.Password
	opts.ClientName = cfg.ClientName
	opts.PoolSize = cfg.PoolSize
	opts.MaxRetries = cfg.MaxRetries
	opts.DialTimeout = cfg.DialTimeout
	opts.ReadTimeout = cfg.ReadTimeout
	opts.WriteTimeout = cfg.WriteTimeout
	opts.ConnMaxIdleTime = cfg.ConnMaxIdleTime
	opts.ConnMaxLifetime = cfg.ConnMaxLifetime
	if cfg.TLS {
		opts.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	return redis.NewUniversalClient(opts), nil
}

func splitAddrs(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if v := strings.TrimSpace(part); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func parseInt(raw string) (int, bool) {
	var n int
	_, err := fmt.Sscanf(raw, "%d", &n)
	return n, err == nil
}
