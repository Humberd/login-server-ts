package gateway

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestConfigFromEnvDefaults(t *testing.T) {
	config, err := ConfigFromEnv(env(map[string]string{
		EnvBackend:        "canary:7180",
		EnvAllowedOrigins: "https://Play.example.com:443, http://localhost:4300/",
		EnvTrustedProxies: "10.1.2.3, 172.16.5.0/12",
	}))

	require.NoError(t, err)
	assert.Equal(t, ":8080", config.Listen)
	assert.Equal(t, ":9090", config.InternalListen)
	assert.Equal(t, []string{"https://play.example.com", "http://localhost:4300"}, config.AllowedOrigins)
	assert.Equal(t, []netip.Prefix{netip.MustParsePrefix("10.1.2.3/32"), netip.MustParsePrefix("172.16.0.0/12")}, config.TrustedProxies)
	assert.Equal(t, Limits{Open: 500, OpenPerIP: 8, NewPerMinutePerIP: 30}, config.Limits)
}

func TestConfigFromEnvReportsEveryProblem(t *testing.T) {
	_, err := ConfigFromEnv(env(map[string]string{
		EnvBackend:        "canary",
		EnvAllowedOrigins: "example.com",
		EnvTrustedProxies: "0.0.0.0/0,proxy",
		EnvMaxOpen:        "none",
		EnvMaxOpenPerIP:   "0",
	}))

	for _, part := range []string{EnvBackend, EnvAllowedOrigins, "trusts everybody", `"proxy"`, EnvMaxOpen, EnvMaxOpenPerIP} {
		assert.ErrorContains(t, err, part)
	}
}

func TestConfigFromEnvBackendPort(t *testing.T) {
	for _, backend := range []string{"canary:game", "canary:0", "canary:70000", ":7180"} {
		_, err := ConfigFromEnv(env(map[string]string{EnvBackend: backend, EnvAllowedOrigins: "https://example.com"}))
		assert.ErrorContains(t, err, EnvBackend, backend)
	}
}

func TestConfigFromEnvNeedsBackendAndOrigins(t *testing.T) {
	_, err := ConfigFromEnv(env(nil))
	assert.ErrorContains(t, err, EnvBackend)
	assert.ErrorContains(t, err, EnvAllowedOrigins)
}
