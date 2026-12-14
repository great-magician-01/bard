// Package logger provides the shared application logger.
package logger

import (
	"fmt"
	stdlog "log"

	"github.com/great-magician-01/logwriter"
)

// Logger writes structured messages to the console and daily log files.
type Logger struct {
	writer *logwriter.Logger
}

// New writes to the console and <directory>/YYYY-MM-DD/bard.log.
func New(directory, level string) (*Logger, error) {
	if directory == "" {
		directory = "data/logs"
	}
	return newWithConfig(logwriter.Config{
		Level:            parseLevel(level),
		Console:          true,
		ConsoleFormatter: logwriter.TextFormatter{},
		File:             true,
		Directory:        directory,
		FilePrefix:       "bard",
		DirectoryByDay:   true,
		QueueSize:        2048,
	})
}

func parseLevel(level string) logwriter.Level {
	switch level {
	case "debug":
		return logwriter.DebugLevel
	case "warn":
		return logwriter.WarnLevel
	case "error":
		return logwriter.ErrorLevel
	default:
		return logwriter.InfoLevel
	}
}

func newWithConfig(cfg logwriter.Config) (*Logger, error) {
	if cfg.OnError == nil {
		cfg.OnError = func(err error) {
			stdlog.Printf("logger: background write failed: %v", err)
		}
	}
	writer, err := logwriter.New(cfg)
	if err != nil {
		return nil, fmt.Errorf("logger: initialize: %w", err)
	}
	return &Logger{writer: writer}, nil
}

// Debug writes a debug message with alternating keys and values.
func (l *Logger) Debug(message string, keysAndValues ...any) {
	if l == nil || l.writer == nil {
		return
	}
	l.report(l.writer.Debug(message, fields(keysAndValues)...))
}

// Info writes an informational message with alternating keys and values.
func (l *Logger) Info(message string, keysAndValues ...any) {
	if l == nil || l.writer == nil {
		return
	}
	l.report(l.writer.Info(message, fields(keysAndValues)...))
}

// Warn writes a warning message with alternating keys and values.
func (l *Logger) Warn(message string, keysAndValues ...any) {
	if l == nil || l.writer == nil {
		return
	}
	l.report(l.writer.Warn(message, fields(keysAndValues)...))
}

// Error writes an error message with alternating keys and values.
func (l *Logger) Error(message string, keysAndValues ...any) {
	if l == nil || l.writer == nil {
		return
	}
	l.report(l.writer.Error(message, fields(keysAndValues)...))
}

// Close flushes accepted messages and closes the current log file.
func (l *Logger) Close() error {
	if l == nil || l.writer == nil {
		return nil
	}
	return l.writer.Close()
}

func (l *Logger) report(err error) {
	if err != nil {
		stdlog.Printf("logger: write failed: %v", err)
	}
}

func fields(keysAndValues []any) []logwriter.Field {
	out := make([]logwriter.Field, 0, (len(keysAndValues)+1)/2)
	for i := 0; i < len(keysAndValues); i += 2 {
		key := fmt.Sprint(keysAndValues[i])
		var value any = "<missing>"
		if i+1 < len(keysAndValues) {
			value = keysAndValues[i+1]
		}
		out = append(out, logwriter.Field{Key: key, Value: value})
	}
	return out
}
