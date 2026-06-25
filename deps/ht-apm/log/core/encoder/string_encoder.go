package encoder

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"
	"unicode/utf8"

	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"
)

// For JSON-escaping; see stringEncoder.safeAddString below.
const _hex = "0123456789abcdef"

var _stringPool = sync.Pool{
	New: func() interface{} {
		return &stringEncoder{
			buf: buffer.NewPool().Get(),
		}
	},
}

func getStringEncoder() *stringEncoder {
	return _stringPool.Get().(*stringEncoder)
}

func putStringEncoder(enc *stringEncoder) {
	enc.buf.Free()
	_stringPool.Put(enc)
}

type stringEncoder struct {
	buf *buffer.Buffer
}

func (s *stringEncoder) AppendBool(val bool) {
	s.buf.AppendBool(val)
}

func (s *stringEncoder) AppendByteString(val []byte) {
	s.buf.AppendByte('"')
	s.safeAddByteString(val)
	s.buf.AppendByte('"')
}

func (s *stringEncoder) AppendComplex128(val complex128) {
	// Cast to a platform-independent, fixed-size type.
	r, i := float64(real(val)), float64(imag(val))
	s.buf.AppendByte('"')
	// Because we're always in a quoted string, we can use strconv without
	// special-casing NaN and +/-Inf.
	s.buf.AppendFloat(r, 64)
	s.buf.AppendByte('+')
	s.buf.AppendFloat(i, 64)
	s.buf.AppendByte('i')
	s.buf.AppendByte('"')
}

func (s *stringEncoder) AppendComplex64(val complex64) {
	s.AppendComplex128(complex128(val))
}

func (s *stringEncoder) AppendFloat64(val float64) {
	switch {
	case math.IsNaN(val):
		s.buf.AppendString("NaN")
	case math.IsInf(val, 1):
		s.buf.AppendString("+Inf")
	case math.IsInf(val, -1):
		s.buf.AppendString("-Inf")
	default:
		s.buf.AppendFloat(val, 64)
	}
}

func (s *stringEncoder) AppendFloat32(val float32) {
	s.AppendFloat64(float64(val))
}

func (s *stringEncoder) AppendInt64(val int64) {
	s.buf.AppendInt(val)
}

func (s *stringEncoder) AppendInt32(val int32) {
	s.buf.AppendInt(int64(val))
}

func (s *stringEncoder) AppendInt16(val int16) {
	s.buf.AppendInt(int64(val))
}

func (s *stringEncoder) AppendInt8(val int8) {
	s.buf.AppendInt(int64(val))
}

func (s *stringEncoder) AppendInt(val int) {
	s.buf.AppendInt(int64(val))
}

func (s *stringEncoder) AppendString(val string) {
	s.buf.AppendByte('"')
	s.safeAddString(val)
	s.buf.AppendByte('"')
}

func (s *stringEncoder) AppendTime(val time.Time) {
	s.buf.AppendTime(val, time.RFC3339)
}

func (s *stringEncoder) AppendUint64(val uint64) {
	s.buf.AppendUint(val)
}

func (s *stringEncoder) AppendUint32(val uint32) {
	s.buf.AppendUint(uint64(val))
}

func (s *stringEncoder) AppendUint16(val uint16) {
	s.buf.AppendUint(uint64(val))
}

func (s *stringEncoder) AppendUint8(val uint8) {
	s.buf.AppendUint(uint64(val))
}

func (s *stringEncoder) AppendUint(val uint) {
	s.buf.AppendUint(uint64(val))
}

func (s *stringEncoder) AppendUintptr(val uintptr) {
	s.buf.AppendUint(uint64(val))
}

func (s *stringEncoder) AppendByte(val byte) {
	s.buf.AppendByte(val)
}

func (s *stringEncoder) AppendDuration(val time.Duration) {
	s.buf.AppendString(val.String())
}

func (s *stringEncoder) AppendInterface(val interface{}) {
	switch val := val.(type) {
	case nil:
		s.buf.AppendString("null")
	case []byte:
		s.AppendByteString(val)
	case string:
		s.AppendString(val)
	case error:
		s.AppendString(val.Error())
	case fmt.Stringer:
		s.AppendString(val.String())
	default:
		b, err := json.Marshal(val)
		if err != nil {
			s.AppendString(fmt.Sprintf("%v", val))
		} else {
			s.buf.Write(b)
		}
	}
}

func (s *stringEncoder) Clone() zapcore.PrimitiveArrayEncoder {
	clone := getStringEncoder()
	if s.buf != nil && s.buf.Len() > 0 {
		clone.buf.Write(s.buf.Bytes())
	}
	return clone
}

func (s *stringEncoder) safeAddString(str string) {
	for i := 0; i < len(str); {
		if b := str[i]; b < utf8.RuneSelf {
			i++
			if 0x20 <= b && b != '\\' && b != '"' {
				s.buf.AppendByte(b)
				continue
			}
			switch b {
			case '\\', '"':
				s.buf.AppendByte('\\')
				s.buf.AppendByte(b)
			case '\n':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('n')
			case '\r':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('r')
			case '\t':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('t')
			default:
				// Encode bytes < 0x20, except for the escape sequences above.
				s.buf.AppendString(`\u00`)
				s.buf.AppendByte(_hex[b>>4])
				s.buf.AppendByte(_hex[b&0xF])
			}
			continue
		}
		c, size := utf8.DecodeRuneInString(str[i:])
		if c == utf8.RuneError && size == 1 {
			s.buf.AppendString(`\ufffd`)
			i++
			continue
		}
		s.buf.AppendString(str[i : i+size])
		i += size
	}
}

func (s *stringEncoder) safeAddByteString(bytes []byte) {
	for i := 0; i < len(bytes); {
		if b := bytes[i]; b < utf8.RuneSelf {
			i++
			if 0x20 <= b && b != '\\' && b != '"' {
				s.buf.AppendByte(b)
				continue
			}
			switch b {
			case '\\', '"':
				s.buf.AppendByte('\\')
				s.buf.AppendByte(b)
			case '\n':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('n')
			case '\r':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('r')
			case '\t':
				s.buf.AppendByte('\\')
				s.buf.AppendByte('t')
			default:
				// Encode bytes < 0x20, except for the escape sequences above.
				s.buf.AppendString(`\u00`)
				s.buf.AppendByte(_hex[b>>4])
				s.buf.AppendByte(_hex[b&0xF])
			}
			continue
		}
		c, size := utf8.DecodeRune(bytes[i:])
		if c == utf8.RuneError && size == 1 {
			s.buf.AppendString(`\ufffd`)
			i++
			continue
		}
		s.buf.Write(bytes[i : i+size])
		i += size
	}
}

// EncodeEntry formats a log entry and fields, returning a buffer and any error.
// The returned buffer is owned by the encoder and will be freed when the encoder
// is put back to the pool. Do not call Free() on the returned buffer.
func (s *stringEncoder) EncodeEntry(ent zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	// Reset buffer if needed
	if s.buf.Len() > 0 {
		s.buf.Reset()
	}

	// Add the message itself.
	s.AppendString(ent.Message)

	// Add fields
	if len(fields) > 0 {
		s.buf.AppendByte(' ')
		s.buf.AppendByte('{')
		for i, f := range fields {
			if i > 0 {
				s.buf.AppendByte(',')
				s.buf.AppendByte(' ')
			}
			f.AddTo(s)
		}
		s.buf.AppendByte('}')
	}

	if ent.Stack != "" {
		s.buf.AppendByte('\n')
		s.buf.AppendString(ent.Stack)
	}

	return s.buf, nil
}

// EncodeEntryToString formats a log entry and fields, returning a string and any error.
// This is a convenience method that handles encoder management internally.
func (s *stringEncoder) EncodeEntryToString(ent zapcore.Entry, fields []zapcore.Field) (string, error) {
	final := s.Clone().(*stringEncoder)
	defer putStringEncoder(final)

	buf, err := final.EncodeEntry(ent, fields)
	if err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (s *stringEncoder) addBinary(bytes []byte) {
	s.buf.AppendByte('"')
	s.buf.AppendString(base64.StdEncoding.EncodeToString(bytes))
	s.buf.AppendByte('"')
}

// AddArray implements zapcore.ObjectEncoder
func (s *stringEncoder) AddArray(key string, arr zapcore.ArrayMarshaler) error {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.buf.AppendByte('[')
	err := arr.MarshalLogArray(s)
	s.buf.AppendByte(']')
	return err
}

// AddObject implements zapcore.ObjectEncoder
func (s *stringEncoder) AddObject(key string, obj zapcore.ObjectMarshaler) error {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.buf.AppendByte('{')
	err := obj.MarshalLogObject(s)
	s.buf.AppendByte('}')
	return err
}

// AddBinary implements zapcore.ObjectEncoder
func (s *stringEncoder) AddBinary(key string, value []byte) {
	s.AddString(key, base64.StdEncoding.EncodeToString(value))
}

// AddByteString implements zapcore.ObjectEncoder
func (s *stringEncoder) AddByteString(key string, value []byte) {
	s.AddString(key, string(value))
}

// AddBool implements zapcore.ObjectEncoder
func (s *stringEncoder) AddBool(key string, value bool) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendBool(value)
}

// AddComplex128 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddComplex128(key string, value complex128) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendComplex128(value)
}

// AddComplex64 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddComplex64(key string, value complex64) {
	s.AddComplex128(key, complex128(value))
}

// AddDuration implements zapcore.ObjectEncoder
func (s *stringEncoder) AddDuration(key string, value time.Duration) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendDuration(value)
}

// AddFloat64 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddFloat64(key string, value float64) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendFloat64(value)
}

// AddFloat32 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddFloat32(key string, value float32) {
	s.AddFloat64(key, float64(value))
}

// AddInt implements zapcore.ObjectEncoder
func (s *stringEncoder) AddInt(key string, value int) {
	s.AddInt64(key, int64(value))
}

// AddInt64 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddInt64(key string, value int64) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendInt64(value)
}

// AddInt32 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddInt32(key string, value int32) {
	s.AddInt64(key, int64(value))
}

// AddInt16 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddInt16(key string, value int16) {
	s.AddInt64(key, int64(value))
}

// AddInt8 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddInt8(key string, value int8) {
	s.AddInt64(key, int64(value))
}

// AddString implements zapcore.ObjectEncoder
func (s *stringEncoder) AddString(key string, value string) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendString(value)
}

// AddTime implements zapcore.ObjectEncoder
func (s *stringEncoder) AddTime(key string, value time.Time) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendTime(value)
}

// AddUint implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUint(key string, value uint) {
	s.AddUint64(key, uint64(value))
}

// AddUint64 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUint64(key string, value uint64) {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendUint64(value)
}

// AddUint32 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUint32(key string, value uint32) {
	s.AddUint64(key, uint64(value))
}

// AddUint16 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUint16(key string, value uint16) {
	s.AddUint64(key, uint64(value))
}

// AddUint8 implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUint8(key string, value uint8) {
	s.AddUint64(key, uint64(value))
}

// AddUintptr implements zapcore.ObjectEncoder
func (s *stringEncoder) AddUintptr(key string, value uintptr) {
	s.AddUint64(key, uint64(value))
}

// AddReflected implements zapcore.ObjectEncoder
func (s *stringEncoder) AddReflected(key string, value interface{}) error {
	s.AppendString(key)
	s.buf.AppendByte(':')
	s.buf.AppendByte(' ')
	s.AppendInterface(value)
	return nil
}

// OpenNamespace implements zapcore.ObjectEncoder
func (s *stringEncoder) OpenNamespace(key string) {
	// 在我们的实现中不需要特殊处理命名空间
}

// AppendArray implements zapcore.ArrayEncoder
func (s *stringEncoder) AppendArray(arr zapcore.ArrayMarshaler) error {
	s.buf.AppendByte('[')
	err := arr.MarshalLogArray(s)
	s.buf.AppendByte(']')
	return err
}

// AppendObject implements zapcore.ArrayEncoder
func (s *stringEncoder) AppendObject(obj zapcore.ObjectMarshaler) error {
	s.buf.AppendByte('{')
	err := obj.MarshalLogObject(s)
	s.buf.AppendByte('}')
	return err
}

// AppendReflected implements zapcore.ArrayEncoder
func (s *stringEncoder) AppendReflected(value interface{}) error {
	s.AppendInterface(value)
	return nil
}
