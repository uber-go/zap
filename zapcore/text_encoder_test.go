// Copyright (c) 2026 Uber Technologies, Inc.
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.

package zapcore_test

import (
	"errors"
	"fmt"
	"io"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	//revive:disable:dot-imports
	. "go.uber.org/zap/zapcore"
)

// encodeText encodes a single entry with a fresh text encoder. If non-nil,
// setup runs against the encoder first, like fields added via Logger.With.
func encodeText(t testing.TB, cfg EncoderConfig, ent Entry, fields []Field, setup func(Encoder)) string {
	t.Helper()

	enc := NewTextEncoder(cfg)
	if setup != nil {
		setup(enc)
	}
	buf, err := enc.EncodeEntry(ent, fields)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer buf.Free()
	return buf.String()
}

// staticReflectedEncoder ignores the value it's asked to encode and writes a
// fixed document, or fails with a fixed error.
type staticReflectedEncoder struct {
	w   io.Writer
	doc string
	err error
}

func (e staticReflectedEncoder) Encode(interface{}) error {
	if e.err != nil {
		return e.err
	}
	_, err := io.WriteString(e.w, e.doc)
	return err
}

func staticReflectedConfig(doc string, err error) EncoderConfig {
	return EncoderConfig{
		NewReflectedEncoder: func(w io.Writer) ReflectedEncoder {
			return staticReflectedEncoder{w: w, doc: doc, err: err}
		},
	}
}

// countingReflectedEncoder writes a string that identifies which encoder
// instance was used and how many times it has been called.
type countingReflectedEncoder struct {
	w         io.Writer
	instance  int
	calls     int
	failFirst bool
}

func (e *countingReflectedEncoder) Encode(interface{}) error {
	e.calls++
	if e.failFirst && e.calls == 1 {
		return errors.New("reflect-fail")
	}
	_, err := fmt.Fprintf(e.w, `"i%dc%d"`, e.instance, e.calls)
	return err
}

func countingReflectedConfig(instances *int, failFirst bool) EncoderConfig {
	return EncoderConfig{
		NewReflectedEncoder: func(w io.Writer) ReflectedEncoder {
			*instances++
			return &countingReflectedEncoder{w: w, instance: *instances, failFirst: failFirst}
		},
	}
}

type textErrorGroup []error

func (e textErrorGroup) Error() string   { return "group" }
func (e textErrorGroup) Errors() []error { return []error(e) }

type textStringer string

func (s textStringer) String() string { return string(s) }

// layoutTimeEncoder is a TimeEncoder that requires the optional
// AppendTimeLayout method on the encoder it's given.
func layoutTimeEncoder(t time.Time, enc PrimitiveArrayEncoder) {
	if enc, ok := enc.(interface{ AppendTimeLayout(time.Time, string) }); ok {
		enc.AppendTimeLayout(t, "2006/<01>")
		return
	}
	enc.AppendString("no AppendTimeLayout")
}

func TestTextEncodeEntry(t *testing.T) {
	noop := EncoderConfig{
		LevelKey:       "L",
		TimeKey:        "T",
		NameKey:        "N",
		CallerKey:      "C",
		MessageKey:     "M",
		EncodeLevel:    func(Level, PrimitiveArrayEncoder) {},
		EncodeTime:     func(time.Time, PrimitiveArrayEncoder) {},
		EncodeName:     func(string, PrimitiveArrayEncoder) {},
		EncodeCaller:   func(EntryCaller, PrimitiveArrayEncoder) {},
		EncodeDuration: func(time.Duration, PrimitiveArrayEncoder) {},
	}

	tests := []struct {
		desc     string
		cfg      EncoderConfig
		ent      Entry
		fields   []Field
		setup    func(Encoder)
		expected string
	}{
		{
			desc: "all metadata, context and fields",
			cfg:  testEncoderConfig(),
			ent:  _testEntry,
			fields: []Field{
				{Key: "n", Type: Int64Type, Integer: 2},
			},
			setup: func(enc Encoder) { enc.AddString("ctx", "v") },
			expected: `"level"="info" "ts"=0 "name"="main" "caller"="foo.go:42" "func"="foo.Foo" "msg"="hello" ` +
				`"ctx"="v" "n"=2 "stacktrace"="fake-stack"` + "\n",
		},
		{
			desc:     "empty config",
			cfg:      EncoderConfig{},
			ent:      _testEntry,
			expected: DefaultLineEnding,
		},
		{
			desc:     "empty message is kept",
			cfg:      EncoderConfig{MessageKey: "msg"},
			ent:      Entry{},
			expected: `"msg"=""` + "\n",
		},
		{
			desc:     "custom line ending",
			cfg:      EncoderConfig{MessageKey: "msg", LineEnding: "<e>"},
			ent:      Entry{Message: "hi"},
			expected: `"msg"="hi"<e>`,
		},
		{
			desc:     "skip line ending",
			cfg:      EncoderConfig{MessageKey: "msg", LineEnding: "<e>", SkipLineEnding: true, ConsoleSeparator: "ignored"},
			ent:      Entry{Message: "hi"},
			expected: `"msg"="hi"`,
		},
		{
			desc:     "zero time, undefined caller, empty name and empty stack are omitted",
			cfg:      testEncoderConfig(),
			ent:      Entry{Level: WarnLevel, Message: "m"},
			expected: `"level"="warn" "msg"="m"` + "\n",
		},
		{
			desc: "nil primitive encoders fall back",
			cfg:  EncoderConfig{LevelKey: "L", TimeKey: "T", NameKey: "N", CallerKey: "C", MessageKey: "M"},
			ent: Entry{
				Level:      WarnLevel,
				Time:       time.Unix(1, 7),
				LoggerName: "log",
				Caller:     NewEntryCaller(1, "/tmp/a.go", 7, true),
				Message:    "x",
			},
			fields:   []Field{{Key: "d", Type: DurationType, Integer: 12}},
			expected: `"L"="warn" "T"=1000000007 "N"="log" "C"="/tmp/a.go:7" "M"="x" "d"=12` + "\n",
		},
		{
			desc: "primitive encoders that append nothing fall back",
			cfg:  noop,
			ent: Entry{
				Level:      WarnLevel,
				Time:       time.Unix(1, 7),
				LoggerName: "log",
				Caller:     NewEntryCaller(1, "/tmp/a.go", 7, true),
				Message:    "x",
			},
			fields:   []Field{{Key: "d", Type: DurationType, Integer: 12}},
			expected: `"L"="warn" "T"=1000000007 "N"="log" "C"="/tmp/a.go:7" "M"="x" "d"=12` + "\n",
		},
		{
			desc: "primitive encoders choose the value type",
			cfg: EncoderConfig{
				LevelKey:       "L",
				TimeKey:        "T",
				NameKey:        "N",
				CallerKey:      "C",
				EncodeLevel:    func(_ Level, enc PrimitiveArrayEncoder) { enc.AppendInt(1) },
				EncodeTime:     func(_ time.Time, enc PrimitiveArrayEncoder) { enc.AppendFloat64(2.5) },
				EncodeName:     func(_ string, enc PrimitiveArrayEncoder) { enc.AppendBool(true) },
				EncodeCaller:   func(_ EntryCaller, enc PrimitiveArrayEncoder) { enc.AppendUint(3) },
				EncodeDuration: func(_ time.Duration, enc PrimitiveArrayEncoder) { enc.AppendString("dur") },
			},
			ent: Entry{
				Time:       time.Unix(1, 7),
				LoggerName: "log",
				Caller:     NewEntryCaller(1, "/tmp/a.go", 7, true),
			},
			fields:   []Field{{Key: "d", Type: DurationType, Integer: int64(time.Second)}},
			expected: `"L"=1 "T"=2.5 "N"=true "C"=3 "d"="dur"` + "\n",
		},
		{
			desc: "time layout encoder",
			cfg:  EncoderConfig{TimeKey: "T", EncodeTime: TimeEncoderOfLayout("2006/01/02")},
			ent:  Entry{Time: time.Date(2026, 8, 10, 1, 2, 3, 0, time.UTC)},
			setup: func(enc Encoder) {
				enc.AddTime("t", time.Date(2026, 8, 11, 0, 0, 0, 0, time.UTC))
				assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
					arr.AppendTime(time.Date(2026, 8, 12, 0, 0, 0, 0, time.UTC))
					return nil
				})))
			},
			expected: `"T"="2026/08/10" "t"="2026/08/11" "a[0]"="2026/08/12"` + "\n",
		},
		{
			desc: "AppendTimeLayout is available to time encoders",
			cfg:  EncoderConfig{TimeKey: "T", EncodeTime: layoutTimeEncoder},
			ent:  Entry{Time: time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC)},
			setup: func(enc Encoder) {
				enc.AddTime("t", time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC))
				assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
					arr.AppendTime(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC))
					return nil
				})))
			},
			expected: `"T"="2026/<08>" "t"="2026/<09>" "a[0]"="2026/<10>"` + "\n",
		},
		{
			desc: "stack trace is not namespaced",
			cfg:  EncoderConfig{MessageKey: "M", StacktraceKey: "S"},
			ent:  Entry{Message: "hello", Stack: "a\nb"},
			fields: []Field{
				{Key: "ns", Type: NamespaceType},
				{Key: "x", Type: Int64Type, Integer: 1},
			},
			expected: `"M"="hello" "ns.x"=1 "S"="a\nb"` + "\n",
		},
		{
			desc:     "empty namespace is kept ahead of the stack trace",
			cfg:      EncoderConfig{StacktraceKey: "S"},
			ent:      Entry{Stack: "trace"},
			fields:   []Field{{Key: "ns", Type: NamespaceType}},
			expected: `"ns"={} "S"="trace"` + "\n",
		},
		{
			desc: "duplicate keys keep their order",
			cfg:  EncoderConfig{},
			fields: []Field{
				{Key: "k", Type: StringType, String: "field"},
			},
			setup: func(enc Encoder) {
				enc.AddString("k", "one")
				enc.AddString("k", "two")
			},
			expected: `"k"="one" "k"="two" "k"="field"` + "\n",
		},
		{
			desc: "inline, stringer and error fields",
			cfg:  EncoderConfig{},
			fields: []Field{
				{Type: InlineMarshalerType, Interface: ObjectMarshalerFunc(func(enc ObjectEncoder) error {
					enc.AddString("in", "v")
					return nil
				})},
				{Key: "s", Type: StringerType, Interface: textStringer("str")},
				{Key: "err", Type: ErrorType, Interface: textErrorGroup{errors.New("a"), errors.New("b")}},
			},
			expected: `"in"="v" "s"="str" "err"="group" "errCauses[0].error"="a" "errCauses[1].error"="b"` + "\n",
		},
		{
			desc: "marshaler errors keep partial output in position",
			cfg:  EncoderConfig{},
			fields: []Field{
				{Key: "obj", Type: ObjectMarshalerType, Interface: ObjectMarshalerFunc(func(enc ObjectEncoder) error {
					enc.AddInt("ok", 1)
					return errors.New("boom")
				})},
				{Key: "arr", Type: ArrayMarshalerType, Interface: ArrayMarshalerFunc(func(enc ArrayEncoder) error {
					enc.AppendString("ok")
					return errors.New("boom")
				})},
				{Key: "after", Type: BoolType, Integer: 1},
			},
			expected: `"obj.ok"=1 "objError"="boom" "arr[0]"="ok" "arrError"="boom" "after"=true` + "\n",
		},
		{
			desc: "reflected encoder errors become error fields",
			cfg:  staticReflectedConfig("", errors.New("custom")),
			fields: []Field{
				{Key: "bad", Type: ReflectType, Interface: struct{}{}},
				{Key: "nil", Type: ReflectType, Interface: nil},
			},
			expected: `"badError"="custom" "nil"=null` + "\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			assert.Equal(t, tt.expected, encodeText(t, tt.cfg, tt.ent, tt.fields, tt.setup), "Incorrect encoded entry.")
		})
	}
}

func TestTextEncoderObjectFields(t *testing.T) {
	tests := []struct {
		desc     string
		f        func(ObjectEncoder)
		expected string
	}{
		{"binary", func(e ObjectEncoder) { e.AddBinary("k", []byte{0, 1}) }, `"k"="AAE="`},
		{"bytestring", func(e ObjectEncoder) { e.AddByteString("k", []byte("a\tb")) }, `"k"="a\tb"`},
		{"bool", func(e ObjectEncoder) { e.AddBool("k", false) }, `"k"=false`},
		{"complex128", func(e ObjectEncoder) { e.AddComplex128("k", 1+2i) }, `"k"="1+2i"`},
		{"complex128/negative imaginary", func(e ObjectEncoder) { e.AddComplex128("k", complex(1e20, -1e-7)) }, `"k"="100000000000000000000-0.0000001i"`},
		{"complex64", func(e ObjectEncoder) { e.AddComplex64("k", 1.5-2.25i) }, `"k"="1.5-2.25i"`},
		{"duration", func(e ObjectEncoder) { e.AddDuration("k", time.Second) }, `"k"=1000000000`},
		{"float64", func(e ObjectEncoder) { e.AddFloat64("k", 1.5) }, `"k"=1.5`},
		{"float64/large", func(e ObjectEncoder) { e.AddFloat64("k", 1e20) }, `"k"=100000000000000000000`},
		{"float64/small", func(e ObjectEncoder) { e.AddFloat64("k", 1e-7) }, `"k"=0.0000001`},
		{"float64/NaN", func(e ObjectEncoder) { e.AddFloat64("k", math.NaN()) }, `"k"="NaN"`},
		{"float64/+Inf", func(e ObjectEncoder) { e.AddFloat64("k", math.Inf(1)) }, `"k"="+Inf"`},
		{"float64/-Inf", func(e ObjectEncoder) { e.AddFloat64("k", math.Inf(-1)) }, `"k"="-Inf"`},
		{"float32", func(e ObjectEncoder) { e.AddFloat32("k", 3.14) }, `"k"=3.14`},
		{"float32/NaN", func(e ObjectEncoder) { e.AddFloat32("k", float32(math.NaN())) }, `"k"="NaN"`},
		{"int", func(e ObjectEncoder) { e.AddInt("k", -42) }, `"k"=-42`},
		{"int64", func(e ObjectEncoder) { e.AddInt64("k", math.MinInt64) }, `"k"=-9223372036854775808`},
		{"int32", func(e ObjectEncoder) { e.AddInt32("k", 42) }, `"k"=42`},
		{"int16", func(e ObjectEncoder) { e.AddInt16("k", 42) }, `"k"=42`},
		{"int8", func(e ObjectEncoder) { e.AddInt8("k", 42) }, `"k"=42`},
		{"string", func(e ObjectEncoder) { e.AddString("k", "v") }, `"k"="v"`},
		{"string/empty", func(e ObjectEncoder) { e.AddString("k", "") }, `"k"=""`},
		{"string/escaped like JSON", func(e ObjectEncoder) { e.AddString("k", "<x>\n\"") }, `"k"="<x>\n\""`},
		{"string/invalid UTF-8 and control", func(e ObjectEncoder) { e.AddString("k", "v\xff<\x01") }, `"k"="v\ufffd<\u0001"`},
		{"time", func(e ObjectEncoder) { e.AddTime("k", time.Unix(1, 7)) }, `"k"=1000000007`},
		{"uint", func(e ObjectEncoder) { e.AddUint("k", 42) }, `"k"=42`},
		{"uint64", func(e ObjectEncoder) { e.AddUint64("k", math.MaxUint64) }, `"k"=18446744073709551615`},
		{"uint32", func(e ObjectEncoder) { e.AddUint32("k", 42) }, `"k"=42`},
		{"uint16", func(e ObjectEncoder) { e.AddUint16("k", 42) }, `"k"=42`},
		{"uint8", func(e ObjectEncoder) { e.AddUint8("k", 42) }, `"k"=42`},
		{"uintptr", func(e ObjectEncoder) { e.AddUintptr("k", 42) }, `"k"=42`},
		{
			desc: "object",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddObject("k", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					o.AddString("a", "b")
					o.AddInt("c", 1)
					return nil
				})))
			},
			expected: `"k.a"="b" "k.c"=1`,
		},
		{
			desc: "object/empty",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddObject("k", ObjectMarshalerFunc(func(ObjectEncoder) error { return nil })))
			},
			expected: `"k"={}`,
		},
		{
			desc: "array/empty",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddArray("k", ArrayMarshalerFunc(func(ArrayEncoder) error { return nil })))
			},
			expected: `"k"=[]`,
		},
		{
			desc: "nested objects and arrays",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddObject("user", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					o.AddString("name", "n")
					assert.NoError(t, o.AddArray("items", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
						arr.AppendInt(1)
						return arr.AppendObject(ObjectMarshalerFunc(func(item ObjectEncoder) error {
							item.AddBool("x", true)
							return nil
						}))
					})))
					return o.AddObject("empty", ObjectMarshalerFunc(func(ObjectEncoder) error { return nil }))
				})))
				e.AddString("after", "v")
			},
			expected: `"user.name"="n" "user.items[0]"=1 "user.items[1].x"=true "user.empty"={} "after"="v"`,
		},
		{
			desc: "key/punctuation is escaped",
			f:    func(e ObjectEncoder) { e.AddString(`a.b\c[d]`, "v") },
			// Path escaping adds one backslash, and JSON quoting doubles it.
			expected: `"a\\.b\\\\c\\[d\\]"="v"`,
		},
		{
			desc:     "key/escaped like JSON",
			f:        func(e ObjectEncoder) { e.AddString("a\xff.\n", "v") },
			expected: `"a\ufffd\\.\n"="v"`,
		},
		{
			desc: "key/empty segments are kept",
			f: func(e ObjectEncoder) {
				e.AddString("", "root")
				assert.NoError(t, e.AddObject("a", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					return o.AddObject("", ObjectMarshalerFunc(func(inner ObjectEncoder) error {
						inner.AddString("b", "nested")
						return nil
					}))
				})))
			},
			expected: `""="root" "a..b"="nested"`,
		},
		{
			desc: "namespace",
			f: func(e ObjectEncoder) {
				e.AddInt("a", 1)
				e.OpenNamespace("n")
				e.AddInt("b", 2)
				e.OpenNamespace("m")
				e.AddInt("c", 3)
			},
			expected: `"a"=1 "n.b"=2 "n.m.c"=3`,
		},
		{
			desc:     "namespace/empty",
			f:        func(e ObjectEncoder) { e.OpenNamespace("n") },
			expected: `"n"={}`,
		},
		{
			desc: "namespace/nested empty",
			f: func(e ObjectEncoder) {
				e.OpenNamespace("n")
				e.OpenNamespace("e")
			},
			expected: `"n.e"={}`,
		},
		{
			desc: "namespace/closed with the object that opened it",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddObject("o", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					o.OpenNamespace("ns")
					o.AddInt("a", 1)
					return nil
				})))
				e.AddInt("b", 2)
			},
			expected: `"o.ns.a"=1 "b"=2`,
		},
		{
			desc: "namespace/empty one in an object survives a later duplicate path",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddObject("o", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					o.OpenNamespace("ns")
					return nil
				})))
				assert.NoError(t, e.AddObject("o", ObjectMarshalerFunc(func(o ObjectEncoder) error {
					return o.AddObject("ns", ObjectMarshalerFunc(func(inner ObjectEncoder) error {
						inner.AddInt("a", 1)
						return nil
					}))
				})))
			},
			expected: `"o.ns"={} "o.ns.a"=1`,
		},
		{
			desc:     "reflected/nil",
			f:        func(e ObjectEncoder) { assert.NoError(t, e.AddReflected("k", nil)) },
			expected: `"k"=null`,
		},
		{
			desc: "reflected/scalars",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddReflected("s", "<x>"))
				assert.NoError(t, e.AddReflected("n", uint64(math.MaxUint64)))
				assert.NoError(t, e.AddReflected("b", true))
				assert.NoError(t, e.AddReflected("p", (*int)(nil)))
			},
			expected: `"s"="<x>" "n"=18446744073709551615 "b"=true "p"=null`,
		},
		{
			desc: "reflected/containers",
			f: func(e ObjectEncoder) {
				assert.NoError(t, e.AddReflected("k", map[string]interface{}{
					"b": []interface{}{1, map[string]int{}, []int{}, nil},
					"a": struct {
						X string `json:"x.y"`
					}{"v"},
				}))
				assert.NoError(t, e.AddReflected("eo", struct{}{}))
				assert.NoError(t, e.AddReflected("ea", []int{}))
			},
			expected: `"k.a.x\\.y"="v" "k.b[0]"=1 "k.b[1]"={} "k.b[2]"=[] "k.b[3]"=null "eo"={} "ea"=[]`,
		},
		{
			desc: "reflected/in a namespace",
			f: func(e ObjectEncoder) {
				e.OpenNamespace("ns")
				assert.NoError(t, e.AddReflected("r", map[string]int{"a": 1}))
			},
			expected: `"ns.r.a"=1`,
		},
		{
			desc: "reflected/empty object in a namespace",
			f: func(e ObjectEncoder) {
				e.OpenNamespace("ns")
				assert.NoError(t, e.AddReflected("r", struct{}{}))
			},
			expected: `"ns.r"={}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			got := encodeText(t, EncoderConfig{}, Entry{}, nil, func(enc Encoder) { tt.f(enc) })
			assert.Equal(t, tt.expected+"\n", got, "Unexpected encoder output.")
		})
	}
}

func TestTextEncoderArrays(t *testing.T) {
	tests := []struct {
		desc     string
		f        func(ArrayEncoder)
		expected string
	}{
		{"bool", func(e ArrayEncoder) { e.AppendBool(true) }, `true`},
		{"bytestring", func(e ArrayEncoder) { e.AppendByteString([]byte("a\tb")) }, `"a\tb"`},
		{"complex128", func(e ArrayEncoder) { e.AppendComplex128(1 + 2i) }, `"1+2i"`},
		{"complex64", func(e ArrayEncoder) { e.AppendComplex64(1 - 2i) }, `"1-2i"`},
		{"duration", func(e ArrayEncoder) { e.AppendDuration(time.Second) }, `1000000000`},
		{"float64", func(e ArrayEncoder) { e.AppendFloat64(1.5) }, `1.5`},
		{"float64/NaN", func(e ArrayEncoder) { e.AppendFloat64(math.NaN()) }, `"NaN"`},
		{"float32", func(e ArrayEncoder) { e.AppendFloat32(3.14) }, `3.14`},
		{"int", func(e ArrayEncoder) { e.AppendInt(-42) }, `-42`},
		{"int64", func(e ArrayEncoder) { e.AppendInt64(42) }, `42`},
		{"int32", func(e ArrayEncoder) { e.AppendInt32(42) }, `42`},
		{"int16", func(e ArrayEncoder) { e.AppendInt16(42) }, `42`},
		{"int8", func(e ArrayEncoder) { e.AppendInt8(42) }, `42`},
		{"string", func(e ArrayEncoder) { e.AppendString("<x>") }, `"<x>"`},
		{"time", func(e ArrayEncoder) { e.AppendTime(time.Unix(1, 7)) }, `1000000007`},
		{"uint", func(e ArrayEncoder) { e.AppendUint(42) }, `42`},
		{"uint64", func(e ArrayEncoder) { e.AppendUint64(42) }, `42`},
		{"uint32", func(e ArrayEncoder) { e.AppendUint32(42) }, `42`},
		{"uint16", func(e ArrayEncoder) { e.AppendUint16(42) }, `42`},
		{"uint8", func(e ArrayEncoder) { e.AppendUint8(42) }, `42`},
		{"uintptr", func(e ArrayEncoder) { e.AppendUintptr(42) }, `42`},
		{"reflected", func(e ArrayEncoder) { assert.NoError(t, e.AppendReflected("v")) }, `"v"`},
		{
			desc: "time layout",
			f: func(e ArrayEncoder) {
				enc, ok := e.(interface{ AppendTimeLayout(time.Time, string) })
				require.True(t, ok, "Expected the array encoder to support AppendTimeLayout.")
				enc.AppendTimeLayout(time.Date(2026, 8, 10, 0, 0, 0, 0, time.UTC), "2006/<01>")
			},
			expected: `"2026/<08>"`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			// Append twice to check that every method advances the index.
			got := encodeText(t, EncoderConfig{}, Entry{}, nil, func(enc Encoder) {
				assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
					tt.f(arr)
					tt.f(arr)
					return nil
				})))
			})
			expected := fmt.Sprintf(`"a[0]"=%v "a[1]"=%v`, tt.expected, tt.expected) + "\n"
			assert.Equal(t, expected, got, "Unexpected encoder output.")
		})
	}

	t.Run("nested", func(t *testing.T) {
		got := encodeText(t, EncoderConfig{}, Entry{}, nil, func(enc Encoder) {
			assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
				assert.NoError(t, arr.AppendArray(ArrayMarshalerFunc(func(inner ArrayEncoder) error {
					inner.AppendInt(1)
					inner.AppendInt(2)
					return nil
				})))
				assert.NoError(t, arr.AppendArray(ArrayMarshalerFunc(func(ArrayEncoder) error { return nil })))
				assert.NoError(t, arr.AppendObject(ObjectMarshalerFunc(func(ObjectEncoder) error { return nil })))
				return arr.AppendObject(ObjectMarshalerFunc(func(obj ObjectEncoder) error {
					obj.AddString("k", "v")
					return nil
				}))
			})))
		})
		assert.Equal(t, `"a[0][0]"=1 "a[0][1]"=2 "a[1]"=[] "a[2]"={} "a[3].k"="v"`+"\n", got, "Unexpected encoder output.")
	})
}

func TestTextEncoderPrimitiveEncoder(t *testing.T) {
	tests := []struct {
		desc     string
		f        func(PrimitiveArrayEncoder)
		expected string
	}{
		{"bool", func(e PrimitiveArrayEncoder) { e.AppendBool(true) }, `true`},
		{"bytestring", func(e PrimitiveArrayEncoder) { e.AppendByteString([]byte("a\tb")) }, `"a\tb"`},
		{"complex128", func(e PrimitiveArrayEncoder) { e.AppendComplex128(1 + 2i) }, `"1+2i"`},
		{"complex64", func(e PrimitiveArrayEncoder) { e.AppendComplex64(1 - 2i) }, `"1-2i"`},
		{"float64", func(e PrimitiveArrayEncoder) { e.AppendFloat64(1.5) }, `1.5`},
		{"float32", func(e PrimitiveArrayEncoder) { e.AppendFloat32(3.14) }, `3.14`},
		{"int", func(e PrimitiveArrayEncoder) { e.AppendInt(-42) }, `-42`},
		{"int64", func(e PrimitiveArrayEncoder) { e.AppendInt64(42) }, `42`},
		{"int32", func(e PrimitiveArrayEncoder) { e.AppendInt32(42) }, `42`},
		{"int16", func(e PrimitiveArrayEncoder) { e.AppendInt16(42) }, `42`},
		{"int8", func(e PrimitiveArrayEncoder) { e.AppendInt8(42) }, `42`},
		{"string", func(e PrimitiveArrayEncoder) { e.AppendString("<x>") }, `"<x>"`},
		{"uint", func(e PrimitiveArrayEncoder) { e.AppendUint(42) }, `42`},
		{"uint64", func(e PrimitiveArrayEncoder) { e.AppendUint64(42) }, `42`},
		{"uint32", func(e PrimitiveArrayEncoder) { e.AppendUint32(42) }, `42`},
		{"uint16", func(e PrimitiveArrayEncoder) { e.AppendUint16(42) }, `42`},
		{"uint8", func(e PrimitiveArrayEncoder) { e.AppendUint8(42) }, `42`},
		{"uintptr", func(e PrimitiveArrayEncoder) { e.AppendUintptr(42) }, `42`},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			cfg := EncoderConfig{
				LevelKey:    "L",
				EncodeLevel: func(_ Level, enc PrimitiveArrayEncoder) { tt.f(enc) },
			}
			assert.Equal(t, `"L"=`+tt.expected+"\n", encodeText(t, cfg, Entry{}, nil, nil), "Unexpected encoder output.")
		})
	}
}

func TestTextEncoderReflectedDocumentOrder(t *testing.T) {
	// Go's encoding/json never emits duplicate names or exponents like this,
	// but a custom ReflectedEncoder can.
	cfg := staticReflectedConfig(`{"a":1,"a":2,"b":[{},3,[]],"n":1e+09,"s":"<x>","z":null,"t":true}`, nil)
	got := encodeText(t, cfg, Entry{}, []Field{{Key: "r", Type: ReflectType, Interface: struct{}{}}}, nil)
	assert.Equal(t,
		`"r.a"=1 "r.a"=2 "r.b[0]"={} "r.b[1]"=3 "r.b[2]"=[] "r.n"=1e+09 "r.s"="<x>" "r.z"=null "r.t"=true`+"\n",
		got,
		"Unexpected encoder output.",
	)
}

func TestTextEncoderReflectedInvalidJSON(t *testing.T) {
	tests := []struct {
		desc string
		doc  string
	}{
		{"empty", ""},
		{"truncated object", `{"a":1`},
		{"truncated object after name", `{"a":1,"b"`},
		{"truncated array", `[1,[2`},
		{"invalid object name", `{1:2}`},
		{"invalid array element", `[1,}`},
		{"mismatched object end", `{"a":1]`},
		{"mismatched array end", `[1}`},
		{"trailing value", `{"a":1} {"b":2}`},
		{"trailing garbage", `{"a":1} x`},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			cfg := staticReflectedConfig(tt.doc, nil)

			t.Run("AddReflected", func(t *testing.T) {
				got := encodeText(t, cfg, Entry{}, nil, func(enc Encoder) {
					enc.AddString("before", "v")
					err := enc.AddReflected("r", struct{}{})
					assert.ErrorContains(t, err, "invalid reflected JSON")
					enc.AddInt("after", 1)
				})
				assert.Equal(t, `"before"="v" "after"=1`+"\n", got, "Expected no output from the rejected document.")
			})

			t.Run("AppendReflected", func(t *testing.T) {
				got := encodeText(t, cfg, Entry{}, nil, func(enc Encoder) {
					assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
						arr.AppendString("zero")
						assert.Error(t, arr.AppendReflected(struct{}{}))
						arr.AppendString("two")
						return nil
					})))
				})
				assert.Equal(t, `"a[0]"="zero" "a[2]"="two"`+"\n", got, "Expected the rejected element to keep its index.")
			})

			t.Run("Field", func(t *testing.T) {
				buf, err := NewTextEncoder(cfg).EncodeEntry(Entry{}, []Field{
					{Key: "r", Type: ReflectType, Interface: struct{}{}},
					{Key: "after", Type: Int64Type, Integer: 1},
				})
				require.NoError(t, err, "Unexpected text encoding error.")
				defer buf.Free()
				assert.Regexp(t, `^"rError"="invalid reflected JSON: [^"]+" "after"=1\n$`, buf.String(), "Unexpected encoder output.")
			})
		})
	}
}

func TestTextEncoderFailedReflectedAppend(t *testing.T) {
	cfg := staticReflectedConfig("", errors.New("hook"))

	t.Run("index is reserved", func(t *testing.T) {
		got := encodeText(t, cfg, Entry{}, nil, func(enc Encoder) {
			assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
				assert.EqualError(t, arr.AppendReflected(struct{}{}), "hook")
				arr.AppendString("after")
				return nil
			})))
		})
		assert.Equal(t, `"a[1]"="after"`+"\n", got, "Unexpected encoder output.")
	})

	t.Run("array without elements is empty", func(t *testing.T) {
		got := encodeText(t, cfg, Entry{}, nil, func(enc Encoder) {
			assert.NoError(t, enc.AddArray("a", ArrayMarshalerFunc(func(arr ArrayEncoder) error {
				assert.EqualError(t, arr.AppendReflected(struct{}{}), "hook")
				return nil
			})))
		})
		assert.Equal(t, `"a"=[]`+"\n", got, "Unexpected encoder output.")
	})
}

func TestTextEncoderReflectedEncoderReuse(t *testing.T) {
	t.Run("context fields share one", func(t *testing.T) {
		var instances int
		got := encodeText(t, countingReflectedConfig(&instances, false), Entry{}, nil, func(enc Encoder) {
			assert.NoError(t, enc.AddReflected("one", 1))
			assert.NoError(t, enc.AddReflected("two", 2))
		})
		assert.Equal(t, `"one"="i1c1" "two"="i1c2"`+"\n", got, "Unexpected encoder output.")
		assert.Equal(t, 1, instances, "Unexpected number of reflected encoders.")
	})

	t.Run("entry fields share one", func(t *testing.T) {
		var instances int
		got := encodeText(t, countingReflectedConfig(&instances, false), Entry{}, []Field{
			{Key: "one", Type: ReflectType, Interface: 1},
			{Key: "two", Type: ReflectType, Interface: 2},
		}, nil)
		assert.Equal(t, `"one"="i1c1" "two"="i1c2"`+"\n", got, "Unexpected encoder output.")
		assert.Equal(t, 1, instances, "Unexpected number of reflected encoders.")
	})

	t.Run("kept after an error", func(t *testing.T) {
		var instances int
		got := encodeText(t, countingReflectedConfig(&instances, true), Entry{}, []Field{
			{Key: "bad", Type: ReflectType, Interface: 1},
			{Key: "good", Type: ReflectType, Interface: 2},
		}, nil)
		assert.Equal(t, `"badError"="reflect-fail" "good"="i1c2"`+"\n", got, "Unexpected encoder output.")
		assert.Equal(t, 1, instances, "Unexpected number of reflected encoders.")
	})

	t.Run("not shared between context and entry", func(t *testing.T) {
		var instances int
		enc := NewTextEncoder(countingReflectedConfig(&instances, false))
		require.NoError(t, enc.AddReflected("ctx", 1))

		for i := 0; i < 2; i++ {
			buf, err := enc.EncodeEntry(Entry{}, []Field{
				{Key: "one", Type: ReflectType, Interface: 2},
				{Key: "two", Type: ReflectType, Interface: 3},
			})
			require.NoError(t, err, "Unexpected text encoding error.")
			expected := fmt.Sprintf(`"ctx"="i1c1" "one"="i%dc1" "two"="i%dc2"`, i+2, i+2) + "\n"
			assert.Equal(t, expected, buf.String(), "Unexpected encoder output.")
			buf.Free()
		}
		assert.Equal(t, 3, instances, "Unexpected number of reflected encoders.")
	})

	t.Run("not shared with clones", func(t *testing.T) {
		var instances int
		parent := NewTextEncoder(countingReflectedConfig(&instances, false))
		require.NoError(t, parent.AddReflected("one", 1))
		require.NoError(t, parent.AddReflected("two", 2))
		clone := parent.Clone()
		require.NoError(t, clone.AddReflected("three", 3))

		p, err := parent.EncodeEntry(Entry{}, nil)
		require.NoError(t, err, "Unexpected text encoding error.")
		defer p.Free()
		c, err := clone.EncodeEntry(Entry{}, nil)
		require.NoError(t, err, "Unexpected text encoding error.")
		defer c.Free()

		assert.Equal(t, `"one"="i1c1" "two"="i1c2"`+"\n", p.String(), "Unexpected parent output.")
		assert.Equal(t, `"one"="i1c1" "two"="i1c2" "three"="i2c1"`+"\n", c.String(), "Unexpected clone output.")
		assert.Equal(t, 2, instances, "Unexpected number of reflected encoders.")
	})
}

func TestTextEncoderNamespaceFields(t *testing.T) {
	inline := func(f func(ObjectEncoder) error) Field {
		return Field{Type: InlineMarshalerType, Interface: ObjectMarshalerFunc(f)}
	}

	tests := []struct {
		desc     string
		setup    func(Encoder)
		fields   []Field
		expected string
	}{
		{
			desc:  "inline field lands in the open namespace",
			setup: func(enc Encoder) { enc.OpenNamespace("n") },
			fields: []Field{inline(func(enc ObjectEncoder) error {
				enc.AddString("x", "y")
				return nil
			})},
			expected: `"n.x"="y"`,
		},
		{
			desc: "empty inline field leaves the namespace empty",
			setup: func(enc Encoder) {
				enc.OpenNamespace("n")
				enc.OpenNamespace("e")
			},
			fields:   []Field{inline(func(ObjectEncoder) error { return nil })},
			expected: `"n.e"={}`,
		},
		{
			desc: "reflected field",
			fields: []Field{
				{Key: "ns", Type: NamespaceType},
				{Key: "r", Type: ReflectType, Interface: 1},
			},
			expected: `"ns.r"=1`,
		},
		{
			desc: "reflected value in an inline field",
			fields: []Field{
				{Key: "ns", Type: NamespaceType},
				inline(func(enc ObjectEncoder) error { return enc.AddReflected("r", 1) }),
			},
			expected: `"ns.r"=1`,
		},
		{
			desc:     "namespace field without children",
			fields:   []Field{{Key: "ns", Type: NamespaceType}},
			expected: `"ns"={}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			got := encodeText(t, EncoderConfig{}, Entry{}, tt.fields, tt.setup)
			assert.Equal(t, tt.expected+"\n", got, "Unexpected encoder output.")
		})
	}
}

func TestTextEncoderEncodeEntryDoesNotMutate(t *testing.T) {
	enc := NewTextEncoder(EncoderConfig{MessageKey: "M", StacktraceKey: "S"})
	enc.OpenNamespace("ctx")
	enc.AddString("a", "b")
	enc.OpenNamespace("open")

	ent := Entry{Message: "hello", Stack: "trace"}
	fields := []Field{{Key: "x", Type: Int64Type, Integer: 1}}

	for i := 0; i < 2; i++ {
		buf, err := enc.EncodeEntry(ent, fields)
		require.NoError(t, err, "Unexpected text encoding error.")
		assert.Equal(t, `"M"="hello" "ctx.a"="b" "ctx.open.x"=1 "S"="trace"`+"\n", buf.String(), "Unexpected output on call %d.", i)
		buf.Free()
	}

	buf, err := enc.EncodeEntry(ent, nil)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer buf.Free()
	assert.Equal(t, `"M"="hello" "ctx.a"="b" "ctx.open"={} "S"="trace"`+"\n", buf.String(), "Expected fields from earlier entries not to stick.")
}

func TestTextEncoderClone(t *testing.T) {
	parent := NewTextEncoder(EncoderConfig{})
	parent.AddString("a", "one")
	parent.OpenNamespace("p")

	clone := parent.Clone()
	clone.OpenNamespace("n")
	clone.AddString("b", "two")
	parent.AddString("c", "three")

	p, err := parent.EncodeEntry(Entry{}, nil)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer p.Free()
	c, err := clone.EncodeEntry(Entry{}, nil)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer c.Free()

	assert.Equal(t, `"a"="one" "p.c"="three"`+"\n", p.String(), "Unexpected parent output.")
	assert.Equal(t, `"a"="one" "p.n.b"="two"`+"\n", c.String(), "Unexpected clone output.")
}

func TestTextEncoderBuffersAreIndependent(t *testing.T) {
	enc := NewTextEncoder(EncoderConfig{MessageKey: "M"})

	one, err := enc.EncodeEntry(Entry{Message: "one"}, nil)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer one.Free()
	two, err := enc.EncodeEntry(Entry{Message: "two"}, nil)
	require.NoError(t, err, "Unexpected text encoding error.")
	defer two.Free()

	assert.Equal(t, `"M"="one"`+"\n", one.String(), "Unexpected first entry.")
	assert.Equal(t, `"M"="two"`+"\n", two.String(), "Unexpected second entry.")
}
