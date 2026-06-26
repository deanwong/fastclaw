package apmsdk

import (
	"errors"
	"os"
	"strings"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
)

var ErrMissingConfigEnv = errors.New("HTAPM_APOLLO_ENV or HTAPM_SYSNO is required")

func HasConfigEnv() bool {
	return strings.TrimSpace(os.Getenv("HTAPM_APOLLO_ENV")) != "" ||
		strings.TrimSpace(os.Getenv("HTAPM_SYSNO")) != ""
}

func EnsureConfigured() error {
	if !HasConfigEnv() {
		return ErrMissingConfigEnv
	}
	if _, err := apmcore.GetConfigManager(); err == nil {
		return nil
	}
	_, err := apmcore.NewConfigManager()
	return err
}
