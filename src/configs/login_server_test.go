package configs

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"golang.org/x/time/rate"
)

func TestGetHttpLoginConfigs(t *testing.T) {
	tests := []struct {
		name string
		want HttpLoginConfigs
	}{{
		name: "Default Http Configs",
		want: HttpLoginConfigs{
			Ip:   "",
			Port: 80,
		},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, getHttpLoginConfigs())
		})
	}
}

func TestGetLogLevel(t *testing.T) {
	tests := []struct {
		name     string
		want     logrus.Level
		envValue string
	}{{
		name: "LogLevel defaults to INFO",
		want: logrus.InfoLevel,
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.TraceLevel,
		envValue: "trace",
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.DebugLevel,
		envValue: "debug",
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.WarnLevel,
		envValue: "warn",
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.ErrorLevel,
		envValue: "error",
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.FatalLevel,
		envValue: "fatal",
	}, {
		name:     "LogLevel defaults to INFO",
		want:     logrus.PanicLevel,
		envValue: "panic",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.envValue != "" {
				err := os.Setenv(EnvLogLevel, tt.envValue)
				assert.Nil(t, err)
			}
			assert.Equal(t, tt.want, GetLogLevel())
			if tt.envValue != "" {
				err := os.Unsetenv(EnvLogLevel)
				assert.Nil(t, err)
			}
		})
	}
}

func TestGetLogFile(t *testing.T) {
	t.Run("defaults when unset", func(t *testing.T) {
		original, exists := os.LookupEnv(EnvLogFile)
		assert.NoError(t, os.Unsetenv(EnvLogFile))
		t.Cleanup(func() {
			if exists {
				assert.NoError(t, os.Setenv(EnvLogFile, original))
				return
			}
			assert.NoError(t, os.Unsetenv(EnvLogFile))
		})

		assert.Equal(t, "", GetLogFile())
	})

	t.Run("uses configured path", func(t *testing.T) {
		t.Setenv(EnvLogFile, "custom.log")
		assert.Equal(t, "custom.log", GetLogFile())
	})

	t.Run("can be disabled with explicit empty value", func(t *testing.T) {
		t.Setenv(EnvLogFile, "")
		assert.Equal(t, "", GetLogFile())
	})
}

func TestGetLoginServerConfigs(t *testing.T) {
	tests := []struct {
		name string
		want LoginServerConfigs
	}{{
		name: "Default Login Configs",
		want: LoginServerConfigs{
			Http: HttpLoginConfigs{
				Ip:   "",
				Port: 80,
			},
			Grpc: GrpcLoginConfigs{
				Ip:   "127.0.0.1",
				Port: 9090,
			},
			RateLimiter: RateLimiter{
				Burst: 5,
				Rate:  rate.Limit(2),
			},
		},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, GetLoginServerConfigs())
		})
	}
}

func TestGetRateLimiterConfigs(t *testing.T) {
	tests := []struct {
		name string
		want RateLimiter
	}{{
		name: "Default Rate Limiter Configs",
		want: RateLimiter{
			Burst: 5,
			Rate:  2,
		},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, GetRateLimiterConfigs())
		})
	}
}

func TestGetGrpcLoginConfigs(t *testing.T) {
	tests := []struct {
		name string
		want GrpcLoginConfigs
	}{{
		name: "Default Grpc Configs",
		want: GrpcLoginConfigs{
			Ip:   "127.0.0.1",
			Port: 9090,
		},
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, getGrpcLoginConfigs())
		})
	}
}

func TestHttpLoginConfigs_Format(t *testing.T) {
	type fields struct {
		Ip     string
		Port   int
		Config Config
	}
	tests := []struct {
		name   string
		fields fields
		want   string
	}{{
		name: "Test Http Configs format",
		fields: fields{
			Ip:   "0.0.0.0",
			Port: 8080,
		},
		want: "0.0.0.0:8080",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			httpLoginConfigs := &HttpLoginConfigs{
				Ip:     tt.fields.Ip,
				Port:   tt.fields.Port,
				Config: tt.fields.Config,
			}
			assert.Equal(t, tt.want, httpLoginConfigs.Format())
		})
	}
}

func TestLoginServerConfigs_Format(t *testing.T) {
	type fields struct {
		Http        HttpLoginConfigs
		Grpc        GrpcLoginConfigs
		RateLimiter RateLimiter
		Config      Config
	}
	tests := []struct {
		name   string
		fields fields
		want   string
	}{{
		name: "Test Http Configs format",
		fields: fields{
			Http: HttpLoginConfigs{
				Ip:   "0.0.0.0",
				Port: 8080,
			},
			Grpc: GrpcLoginConfigs{
				Ip:   "0.0.0.0",
				Port: 9090,
			},
			RateLimiter: RateLimiter{
				Rate:  10,
				Burst: 30,
			},
		},
		want: "OTBR Login Server running!!! http: 0.0.0.0:8080 |" +
			" gRPC: 0.0.0.0:9090 | rate limit: 10/30",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			loginServerConfigs := &LoginServerConfigs{
				Http:        tt.fields.Http,
				Grpc:        tt.fields.Grpc,
				RateLimiter: tt.fields.RateLimiter,
				Config:      tt.fields.Config,
			}
			assert.Equal(t, tt.want, loginServerConfigs.Format())
		})
	}
}

func TestRateLimiter_Format(t *testing.T) {
	type fields struct {
		Burst  int
		Rate   rate.Limit
		Config Config
	}
	tests := []struct {
		name   string
		fields fields
		want   string
	}{{
		name: "Rate Limit Configs Format",
		fields: fields{
			Burst: 10,
			Rate:  7,
		},
		want: "rate limit: 7/10",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rateLimiterConfigs := &RateLimiter{
				Burst:  tt.fields.Burst,
				Rate:   tt.fields.Rate,
				Config: tt.fields.Config,
			}
			assert.Equal(t, tt.want, rateLimiterConfigs.Format())
		})
	}
}

func TestGrpcLoginConfigs_Format(t *testing.T) {
	type fields struct {
		Ip     string
		Port   int
		Config Config
	}
	tests := []struct {
		name   string
		fields fields
		want   string
	}{{
		name: "Grpc Login Configs Format",
		fields: fields{
			Ip:   "1.1.1.1",
			Port: 53201,
		},
		want: "1.1.1.1:53201",
	}}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			grpcLoginConfigs := &GrpcLoginConfigs{
				Ip:     tt.fields.Ip,
				Port:   tt.fields.Port,
				Config: tt.fields.Config,
			}
			assert.Equal(t, tt.want, grpcLoginConfigs.Format())
		})
	}
}

func TestGetLoginFreePremium(t *testing.T) {
	serverPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(serverPath, "config.lua"), []byte("serverName = \"Test\"\nfreePremium = true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name       string
		value      string
		serverPath string
		want       bool
	}{
		{name: "unset and no server path means off"},
		{name: "true", value: "true", want: true},
		{name: "one", value: "1", want: true},
		{name: "true with spaces and capitals", value: " True ", want: true},
		{name: "not a boolean means off", value: "yes please"},
		{name: "unset follows the game server config", serverPath: serverPath, want: true},
		{name: "false wins over the game server config", value: "false", serverPath: serverPath},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvLoginFreePremiumKey, tt.value)
			t.Setenv(EnvServerPathKey, tt.serverPath)
			assert.Equal(t, tt.want, GetLoginFreePremium())
		})
	}
}

func TestGetLoginWebSessionOrigin(t *testing.T) {
	for value, want := range map[string]string{
		"":                            "",
		" https://play.example.com ":  "https://play.example.com",
		"http://localhost:4300":       "http://localhost:4300",
		"https://play.example.com/":   "",
		"https://play.example.com/x":  "",
		"https://Play.example.com":    "",
		"https://a@play.example.com":  "",
		"play.example.com":            "",
		"null":                        "",
		"*":                           "",
		"https://a.example,https://b": "",
	} {
		t.Run(value, func(t *testing.T) {
			t.Setenv(EnvLoginWebSessionOriginKey, value)
			origin, err := GetLoginWebSessionOrigin()
			assert.Equal(t, want, origin)
			assert.Equal(t, want == "" && value != "", err != nil)
		})
	}
}
