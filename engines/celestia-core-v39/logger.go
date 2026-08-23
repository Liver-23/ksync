package celestia_core_v39

import (
	"fmt"
	"io"
	"os"

	"github.com/KYVENetwork/cometbft/v39/libs/log"
	"github.com/rs/zerolog"
)

const engineName = "CELESTIA-CORE-V39"

var (
	engineLogger = EngineLogger{logger: newEngineLogger(engineName)}
)

func newEngineLogger(name string, keyvals ...interface{}) zerolog.Logger {
	writer := io.MultiWriter(os.Stdout)
	customConsoleWriter := zerolog.ConsoleWriter{Out: writer}
	customConsoleWriter.FormatCaller = func(i interface{}) string {
		return fmt.Sprintf("\x1b[36m[%s]\x1b[0m", name)
	}

	loggerWith := zerolog.New(customConsoleWriter).With()
	if len(keyvals) > 1 {
		for i := 0; i < len(keyvals); i = i + 2 {
			loggerWith = loggerWith.Str(fmt.Sprintf("%v", keyvals[i]), fmt.Sprintf("%v", keyvals[i+1]))
		}
	}

	return loggerWith.Timestamp().Logger()
}

type EngineLogger struct {
	logger zerolog.Logger
}

func (l EngineLogger) Trace(msg string, keyvals ...interface{}) {
	l.Debug(msg, keyvals...)
}

func (l EngineLogger) Debug(msg string, keyvals ...interface{}) {
	logger := l.logger.Debug()

	for i := 0; i < len(keyvals); i = i + 2 {
		logger = logger.Any(fmt.Sprintf("%s", keyvals[i]), keyvals[i+1])
	}

	logger.Msg(msg)
}

func (l EngineLogger) Info(msg string, keyvals ...interface{}) {
	logger := l.logger.Info()

	for i := 0; i < len(keyvals); i = i + 2 {
		if keyvals[i] == "hash" || keyvals[i] == "appHash" {
			logger = logger.Str(fmt.Sprintf("%v", keyvals[i]), fmt.Sprintf("%s", keyvals[i+1]))
		} else {
			logger = logger.Any(fmt.Sprintf("%s", keyvals[i]), keyvals[i+1])
		}
	}

	logger.Msg(msg)
}

func (l EngineLogger) Error(msg string, keyvals ...interface{}) {
	logger := l.logger.Error()

	for i := 0; i < len(keyvals); i = i + 2 {
		logger = logger.Any(fmt.Sprintf("%s", keyvals[i]), keyvals[i+1])
	}

	logger.Msg(msg)
}

func (l EngineLogger) With(keyvals ...interface{}) log.Logger {
	return EngineLogger{logger: newEngineLogger(engineName, keyvals...)}
}
