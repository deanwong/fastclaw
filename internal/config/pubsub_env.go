package config

import "os"

type EnvPubSub struct {
	Backend string // FASTCLAW_PUBSUB_BACKEND — "pg" or "redis"
	Channel string // FASTCLAW_PUBSUB_CHANNEL — default fastclaw.pubsub
	PGDSN   string // FASTCLAW_PUBSUB_PG_DSN — postgres DSN for LISTEN/NOTIFY
	Enabled bool   // FASTCLAW_PUBSUB_ENABLED
}

type EnvRedis struct {
	URL string // FASTCLAW_REDIS_URL — redis connection URL
}

type EnvTurnLifecycle struct {
	Enabled bool // FASTCLAW_TURN_LIFECYCLE_ENABLED
}

type EnvTurnStop struct {
	Enabled bool // FASTCLAW_TURNSTOP_ENABLED — legacy alias for turn lifecycle stop control
}

func loadPubSubEnv(cfg *EnvConfig) {
	pubSubEnabledSet := false
	if v := os.Getenv("FASTCLAW_PUBSUB_ENABLED"); v != "" {
		cfg.PubSub.Enabled = v == "true" || v == "1"
		pubSubEnabledSet = true
	}
	if v := os.Getenv("FASTCLAW_PUBSUB_BACKEND"); v != "" {
		cfg.PubSub.Backend = v
		cfg.PubSub.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_PUBSUB_CHANNEL"); v != "" {
		cfg.PubSub.Channel = v
	}
	if v := os.Getenv("FASTCLAW_PUBSUB_PG_DSN"); v != "" {
		cfg.PubSub.PGDSN = v
	}
	if v := os.Getenv("FASTCLAW_REDIS_URL"); v != "" {
		cfg.Redis.URL = v
	}
	if v := os.Getenv("FASTCLAW_TURN_LIFECYCLE_ENABLED"); v != "" {
		cfg.TurnLifecycle.Enabled = v == "true" || v == "1"
	}
	if v := os.Getenv("FASTCLAW_TURNSTOP_ENABLED"); v != "" {
		cfg.TurnStop.Enabled = v == "true" || v == "1"
		if cfg.TurnStop.Enabled {
			cfg.TurnLifecycle.Enabled = true
		}
	}
	if cfg.TurnLifecycle.Enabled && !pubSubEnabledSet {
		cfg.PubSub.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_TURNSTOP_BACKEND"); v != "" {
		if cfg.PubSub.Backend == "" {
			cfg.PubSub.Backend = v
			cfg.PubSub.Enabled = true
		}
		cfg.TurnStop.Enabled = true
		cfg.TurnLifecycle.Enabled = true
	}
	if v := os.Getenv("FASTCLAW_TURNSTOP_CHANNEL"); v != "" {
		if cfg.PubSub.Channel == "" {
			cfg.PubSub.Channel = v
		}
	}
	if v := os.Getenv("FASTCLAW_TURNSTOP_REDIS_URL"); v != "" {
		if cfg.Redis.URL == "" {
			cfg.Redis.URL = v
		}
	}
	if v := os.Getenv("FASTCLAW_TURNSTOP_PG_DSN"); v != "" {
		if cfg.PubSub.PGDSN == "" {
			cfg.PubSub.PGDSN = v
		}
	}
}
