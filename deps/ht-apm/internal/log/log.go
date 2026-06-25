package log

import (
	"fmt"
	stdlog "log"
	"os"
)

var Logger LoggerInterface

func init() {
	Logger = NewStdLogger()
}

func InitLogger(ILogger LoggerInterface) {
	Logger = ILogger
}

type LoggerInterface interface {
	Debugf(format string, params ...interface{})
	Infof(format string, params ...interface{})
	Warnf(format string, params ...interface{})
	Errorf(format string, params ...interface{})

	Debug(v ...interface{})
	Info(v ...interface{})
	Warn(v ...interface{})
	Error(v ...interface{})

	Sync() error
}

func Debugf(format string, params ...interface{}) {
	Logger.Debugf(format, params...)
}

func Infof(format string, params ...interface{}) {
	Logger.Infof(format, params...)
}

func Warnf(format string, params ...interface{}) {
	Logger.Warnf(format, params...)
}

func Errorf(format string, params ...interface{}) {
	Logger.Errorf(format, params...)
}

func Debug(v ...interface{}) {
	Logger.Debug(v...)
}

func Info(v ...interface{}) {
	Logger.Info(v...)
}

func Warn(v ...interface{}) {
	Logger.Warn(v...)
}

func Error(v ...interface{}) {
	Logger.Error(v...)
}

func Sync() error {
	return Logger.Sync()
}

type StdLogger struct {
	debugLogger *stdlog.Logger
	infoLogger  *stdlog.Logger
	warnLogger  *stdlog.Logger
	errorLogger *stdlog.Logger
}

func NewStdLogger() *StdLogger {
	flags := stdlog.Ldate | stdlog.Ltime | stdlog.Lshortfile

	return &StdLogger{
		debugLogger: stdlog.New(os.Stdout, "[DEBUG] ", flags),
		infoLogger:  stdlog.New(os.Stdout, "[INFO] ", flags),
		warnLogger:  stdlog.New(os.Stderr, "[WARN] ", flags),
		errorLogger: stdlog.New(os.Stderr, "[ERROR] ", flags),
	}
}

func (s *StdLogger) Debugf(format string, params ...interface{}) {
	s.debugLogger.Output(2, fmt.Sprintf(format, params...))
}

func (s *StdLogger) Infof(format string, params ...interface{}) {
	s.infoLogger.Output(2, fmt.Sprintf(format, params...))
}

func (s *StdLogger) Warnf(format string, params ...interface{}) {
	s.warnLogger.Output(2, fmt.Sprintf(format, params...))
}

func (s *StdLogger) Errorf(format string, params ...interface{}) {
	s.errorLogger.Output(2, fmt.Sprintf(format, params...))
}

func (s *StdLogger) Debug(v ...interface{}) {
	s.debugLogger.Output(2, fmt.Sprintln(v...))
}

func (s *StdLogger) Info(v ...interface{}) {
	s.infoLogger.Output(2, fmt.Sprintln(v...))
}

func (s *StdLogger) Warn(v ...interface{}) {
	s.warnLogger.Output(2, fmt.Sprintln(v...))
}

func (s *StdLogger) Error(v ...interface{}) {
	s.errorLogger.Output(2, fmt.Sprintln(v...))
}

func (s *StdLogger) Sync() error {
	return nil
}
