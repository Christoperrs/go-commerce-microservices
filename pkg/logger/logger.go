package logger

import (
	"os"
	"strings"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// New creates a structured JSON Zap logger configured with the service name and
// minimum log level. If logstashAddr is non-empty, logs are also streamed
// asynchronously to Logstash over TCP for ELK Stack ingestion.
func New(serviceName, level, logstashAddr string) (*zap.Logger, func(), error) {
	zapLevel := parseLevel(level)

	encoderCfg := zap.NewProductionEncoderConfig()
	encoderCfg.TimeKey = "timestamp"
	encoderCfg.EncodeTime = zapcore.ISO8601TimeEncoder
	encoderCfg.EncodeLevel = zapcore.LowercaseLevelEncoder
	encoder := zapcore.NewJSONEncoder(encoderCfg)

	cores := []zapcore.Core{
		zapcore.NewCore(encoder, zapcore.AddSync(os.Stdout), zapLevel),
	}

	var lsWriter *LogstashWriter
	if strings.TrimSpace(logstashAddr) != "" {
		lsWriter = NewLogstashWriter(strings.TrimSpace(logstashAddr))
		cores = append(cores, zapcore.NewCore(encoder, lsWriter, zapLevel))
	}

	core := zapcore.NewTee(cores...)
	log := zap.New(core, zap.AddCaller()).With(zap.String("service", serviceName))

	cleanup := func() {
		_ = log.Sync()
		if lsWriter != nil {
			lsWriter.Close()
		}
	}

	return log, cleanup, nil
}

func parseLevel(level string) zapcore.Level {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "debug":
		return zapcore.DebugLevel
	case "warn", "warning":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	default:
		return zapcore.InfoLevel
	}
}
