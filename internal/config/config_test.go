package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Nikola4667636/template/internal/config"
)

const (
	pushURLVariable       = "PUSH_HTTP_URL"
	pushTimeoutVariable   = "PUSH_REQUEST_TIMEOUT"
	checkIntervalVariable = "POSITION_CHECK_INTERVAL"
	staleAfterVariable    = "POSITION_STALE_AFTER"
	workersVariable       = "POSITION_WORKERS"
	queueSizeVariable     = "POSITION_QUEUE_SIZE"
	invalidValue          = "invalid"
	maxConnsVariable      = "DATABASE_MAX_CONNS"
	minConnsVariable      = "DATABASE_MIN_CONNS"
	endpointVariable      = "OTEL_EXPORTER_OTLP_ENDPOINT"
	resourceVariable      = "OTEL_RESOURCE_ATTRIBUTES"
	brokersVariable       = "BROKER_BROKERS"
)

func configure(t *testing.T) {
	t.Helper()
	for name, value := range map[string]string{
		"HTTP_ADDR": ":8080", "HTTP_READ_TIMEOUT": "5s", "HTTP_READ_HEADER_TIMEOUT": "2s",
		"HTTP_WRITE_TIMEOUT": "10s", "HTTP_IDLE_TIMEOUT": "120s", "LOG_LEVEL": "info", "SHUTDOWN_TIMEOUT": "10s",
		"DATABASE_URL": "postgres://localhost/test", maxConnsVariable: "10", minConnsVariable: "0",
		"DATABASE_MAX_CONN_LIFETIME": "30m", "DATABASE_CONNECT_TIMEOUT": "5s", "DATABASE_QUERY_TIMEOUT": "3s",
		"OTEL_SERVICE_NAME": "trip-service", endpointVariable: "http://localhost:4318",
		"OTEL_EXPORTER_OTLP_PROTOCOL": "http/protobuf", resourceVariable: "service.namespace=tripgo,deployment.environment=local",
		"OTEL_TRACES_SAMPLER": "parentbased_always_on", "OTEL_TRACES_SAMPLER_ARG": "",
		"PUSH_GRPC_ADDR": "localhost:9095", "PUSH_TRANSPORT": "http", brokersVariable: "localhost:19092",
		pushURLVariable: "http://localhost:8090", pushTimeoutVariable: "1s",
		checkIntervalVariable: "30s", staleAfterVariable: "60s",
		workersVariable: "4", queueSizeVariable: "100",
	} {
		t.Setenv(name, value)
	}
}

func TestLoadConfig(t *testing.T) {
	configure(t)
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DATABASE_MIN_CONNS != 0 || cfg.DATABASE_MAX_CONNS != 10 || cfg.OTEL_SERVICE_NAME != "trip-service" {
		t.Errorf("configuration fields were not loaded: %+v", cfg)
	}
}

func TestPositionConfigurationDefaults(t *testing.T) {
	configure(t)
	for _, key := range []string{checkIntervalVariable, staleAfterVariable, workersVariable, queueSizeVariable, pushTimeoutVariable} {
		t.Setenv(key, "")
	}
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.POSITION_CHECK_INTERVAL != 30*time.Second || cfg.POSITION_STALE_AFTER != time.Minute ||
		cfg.POSITION_WORKERS != 4 || cfg.POSITION_QUEUE_SIZE != 100 || cfg.PUSH_REQUEST_TIMEOUT != time.Second {
		t.Errorf("unexpected lab 3 defaults: %+v", cfg)
	}
}

func TestLab4Configuration(t *testing.T) {
	configure(t)
	t.Setenv("PUSH_TRANSPORT", "")
	t.Setenv("GRPC_ADDR", "")
	t.Setenv("CONSUMER_WORKERS", "")
	t.Setenv("SUBSCRIBER_BUFFER_SIZE", "")
	cfg, err := config.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PUSH_TRANSPORT != "grpc" || cfg.GRPC_ADDR != ":9091" || cfg.CONSUMER_WORKERS != 4 || cfg.SUBSCRIBER_BUFFER_SIZE != 100 {
		t.Errorf("unexpected lab 4 defaults: %+v", cfg)
	}
}

func TestInvalidConfiguration(t *testing.T) {
	tests := []struct{ name, key, value string }{
		{"missing endpoint", endpointVariable, ""},
		{"relative endpoint", endpointVariable, "localhost:4318"},
		{"invalid endpoint scheme", endpointVariable, "ftp://localhost"},
		{"unsupported protocol", "OTEL_EXPORTER_OTLP_PROTOCOL", "json"},
		{"unsupported sampler", "OTEL_TRACES_SAMPLER", "random"},
		{"invalid resource attributes", resourceVariable, "broken"},
		{"missing resource namespace", resourceVariable, "deployment.environment=local"},
		{"missing resource environment", resourceVariable, "service.namespace=tripgo"},
		{"unknown log level", "LOG_LEVEL", "verbose"},
		{"negative maximum pool size", maxConnsVariable, "-1"},
		{"zero maximum pool size", maxConnsVariable, "0"},
		{"negative minimum pool size", minConnsVariable, "-1"},
		{"minimum exceeds maximum", minConnsVariable, "11"},
		{"int32 overflow", maxConnsVariable, "2147483648"},
		{"invalid duration", "DATABASE_QUERY_TIMEOUT", invalidValue},
		{"zero shutdown budget", "SHUTDOWN_TIMEOUT", "0s"},
		{"missing push endpoint", pushURLVariable, ""},
		{"relative push endpoint", pushURLVariable, "localhost:8090"},
		{"invalid push endpoint scheme", pushURLVariable, "ftp://localhost"},
		{"missing push host", pushURLVariable, "http:///push"},
		{"invalid push timeout", pushTimeoutVariable, invalidValue},
		{"zero push timeout", pushTimeoutVariable, "0s"},
		{"zero check interval", checkIntervalVariable, "0s"},
		{"negative stale interval", staleAfterVariable, "-1s"},
		{"zero workers", workersVariable, "0"},
		{"negative queue size", queueSizeVariable, "-1"},
		{"unknown push transport", "PUSH_TRANSPORT", "tcp"},
		{"missing brokers", brokersVariable, ""},
		{"empty broker address", brokersVariable, "localhost:19092,"},
		{"zero broker timeout", "BROKER_REQUEST_TIMEOUT", "0s"},
		{"zero consumer workers", "CONSUMER_WORKERS", "0"},
		{"zero subscriber buffer", "SUBSCRIBER_BUFFER_SIZE", "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configure(t)
			t.Setenv(tt.key, tt.value)
			if _, err := config.LoadConfig(); err == nil {
				t.Errorf("accepted invalid %s", tt.key)
			}
		})
	}
}

func TestGRPCPushRequiresAddress(t *testing.T) {
	configure(t)
	t.Setenv("PUSH_TRANSPORT", "grpc")
	t.Setenv("PUSH_GRPC_ADDR", "")
	if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), "PUSH_GRPC_ADDR") {
		t.Fatalf("error = %v", err)
	}
}

func TestSamplers(t *testing.T) {
	for _, sampler := range []string{"always_on", "always_off", "parentbased_always_on", "parentbased_always_off", "traceidratio", "parentbased_traceidratio"} {
		t.Run(sampler, func(t *testing.T) {
			configure(t)
			t.Setenv("OTEL_TRACES_SAMPLER", sampler)
			t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0.25")
			cfg, err := config.LoadConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.OTEL_TRACES_SAMPLER_ARG != "0.25" {
				t.Error("sampler argument was lost")
			}
		})
	}
	for _, ratio := range []string{"-0.1", "1.1", "NaN", "Inf", invalidValue} {
		t.Run(ratio, func(t *testing.T) {
			configure(t)
			t.Setenv("OTEL_TRACES_SAMPLER", "traceidratio")
			t.Setenv("OTEL_TRACES_SAMPLER_ARG", ratio)
			if _, err := config.LoadConfig(); err == nil || !strings.Contains(err.Error(), "OTEL_TRACES_SAMPLER_ARG") {
				t.Errorf("invalid ratio error = %v", err)
			}
		})
	}
}
