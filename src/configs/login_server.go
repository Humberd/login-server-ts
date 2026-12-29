package configs

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/sirupsen/logrus"
	"golang.org/x/time/rate"
)

const EnvLoginIpKey = "LOGIN_IP"
const EnvLoginHttpPortKey = "LOGIN_HTTP_PORT"
const EnvLoginGrpcPortKey = "LOGIN_GRPC_PORT"
const EnvLoginGrpcIpKey = "LOGIN_GRPC_IP"
const EnvLoginFreePremiumKey = "LOGIN_FREE_PREMIUM"
const EnvLoginWebSessionOriginKey = "LOGIN_WEB_SESSION_ORIGIN"

const EnvRateLimiterBurstKey = "RATE_LIMITER_BURST"
const EnvRateLimiterRateKey = "RATE_LIMITER_RATE"

type LoginServerConfigs struct {
	Http        HttpLoginConfigs
	Grpc        GrpcLoginConfigs
	RateLimiter RateLimiter
	Config
}

type HttpLoginConfigs struct {
	Ip   string
	Port int
	Config
}

type GrpcLoginConfigs struct {
	Ip   string
	Port int
	Config
}

type RateLimiter struct {
	Burst int
	Rate  rate.Limit
	Config
}

func (loginServerConfigs *LoginServerConfigs) Format() string {
	return fmt.Sprintf(
		"OTBR Login Server running!!! http: %s | gRPC: %s | %s",
		loginServerConfigs.Http.Format(),
		loginServerConfigs.Grpc.Format(),
		loginServerConfigs.RateLimiter.Format(),
	)
}
func GetLoginServerConfigs() LoginServerConfigs {
	return LoginServerConfigs{
		Http:        getHttpLoginConfigs(),
		Grpc:        getGrpcLoginConfigs(),
		RateLimiter: GetRateLimiterConfigs(),
	}
}

// GetLoginFreePremium reports whether accounts without paid time show as free premium in the character list.
// LOGIN_FREE_PREMIUM wins when it holds a boolean; otherwise freePremium of the game server's config.lua under
// SERVER_PATH decides, so the character list follows what the game server grants.
func GetLoginFreePremium() bool {
	if enabled, err := strconv.ParseBool(strings.TrimSpace(GetEnvStr(EnvLoginFreePremiumKey, ""))); err == nil {
		return enabled
	}
	serverPath := strings.TrimSpace(GetEnvStr(EnvServerPathKey, ""))
	if serverPath == "" {
		return false
	}
	manager, err := loadServerConfig(serverPath)
	return err == nil && manager.GetBool("freePremium")
}

// GetLoginWebSessionOrigin is the origin of the page the client in the browser runs on, whose players may log in with
// their session of the website. Empty turns that off, and so does a value no browser would send as an origin.
func GetLoginWebSessionOrigin() (string, error) {
	origin := strings.TrimSpace(GetEnvStr(EnvLoginWebSessionOriginKey, ""))
	if origin == "" {
		return "", nil
	}
	address, err := url.Parse(origin)
	if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Host == "" ||
		origin != strings.ToLower(address.Scheme+"://"+address.Host) {
		return "", fmt.Errorf("%s is not an origin like https://example.com: %q", EnvLoginWebSessionOriginKey, origin)
	}
	return origin, nil
}

func (httpLoginConfigs *HttpLoginConfigs) Format() string {
	return fmt.Sprintf(
		"%s:%d",
		httpLoginConfigs.Ip,
		httpLoginConfigs.Port,
	)
}
func getHttpLoginConfigs() HttpLoginConfigs {
	return HttpLoginConfigs{
		Ip:   GetEnvStr(EnvLoginIpKey, ""),
		Port: GetEnvInt(EnvLoginHttpPortKey, 80),
	}
}

func (grpcLoginConfigs *GrpcLoginConfigs) Format() string {
	return fmt.Sprintf(
		"%s:%d",
		grpcLoginConfigs.Ip,
		grpcLoginConfigs.Port,
	)
}
func getGrpcLoginConfigs() GrpcLoginConfigs {
	return GrpcLoginConfigs{
		// The only gRPC client is this process's own HTTP handler; exposed, 9090 is an unthrottled login oracle.
		Ip:   GetEnvStr(EnvLoginGrpcIpKey, "127.0.0.1"),
		Port: GetEnvInt(EnvLoginGrpcPortKey, 9090),
	}
}

func (rateLimiterConfigs *RateLimiter) Format() string {
	return fmt.Sprintf(
		"rate limit: %.0f/%d",
		rateLimiterConfigs.Rate,
		rateLimiterConfigs.Burst,
	)
}
func GetRateLimiterConfigs() RateLimiter {
	return RateLimiter{
		Burst: GetEnvInt(EnvRateLimiterBurstKey, 5),
		Rate:  rate.Limit(GetEnvInt(EnvRateLimiterRateKey, 2)),
	}
}

const EnvLogLevel = "ENV_LOG_LEVEL"
const EnvLogFile = "ENV_LOG_FILE"

func GetLogLevel() logrus.Level {
	defaultLevel, _ := logrus.Level.MarshalText(logrus.InfoLevel)
	level, _ := logrus.ParseLevel(GetEnvStr(EnvLogLevel, string(defaultLevel)))
	return level
}

func GetLogFile() string {
	return os.Getenv(EnvLogFile)
}
