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

package zapcore

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"
	"unicode/utf8"

	"go.uber.org/zap/buffer"
	"go.uber.org/zap/internal/bufferpool"
	"go.uber.org/zap/internal/pool"
)

var _textPool = pool.New(func() *textEncoder { return &textEncoder{} })

func putTextEncoder(enc *textEncoder) {
	if enc.reflectBuf != nil {
		enc.reflectBuf.Free()
	}
	enc.EncoderConfig = nil
	enc.tokens = nil
	enc.namespaces = nil
	enc.emitted = 0
	enc.reflectBuf = nil
	enc.reflectEnc = nil
	_textPool.Put(enc)
}

type textPathPart struct {
	key   string
	index int
	array bool
}

type textToken struct {
	path      []textPathPart
	value     string
	namespace bool
}

// textEncoder writes an ordered sequence of flattened path/value leaves.
// Keeping paths structured until EncodeEntry avoids ambiguities between keys
// containing punctuation and object/array traversal.
type textEncoder struct {
	*EncoderConfig
	tokens     []textToken
	namespaces []textPathPart
	emitted    uint64
	reflectBuf *buffer.Buffer
	reflectEnc ReflectedEncoder
}

// NewTextEncoder creates an encoder that writes one space-separated token per
// leaf in the form "path"=value. Objects and namespaces are flattened with
// dots, and arrays with bracketed, zero-based indices.
func NewTextEncoder(cfg EncoderConfig) Encoder {
	if cfg.SkipLineEnding {
		cfg.LineEnding = ""
	} else if cfg.LineEnding == "" {
		cfg.LineEnding = DefaultLineEnding
	}
	if cfg.NewReflectedEncoder == nil {
		cfg.NewReflectedEncoder = defaultReflectedEncoder
	}
	return &textEncoder{EncoderConfig: &cfg}
}

func cloneTextPath(path []textPathPart) []textPathPart {
	return append([]textPathPart(nil), path...)
}

func (enc *textEncoder) clone() *textEncoder {
	clone := _textPool.Get()
	clone.EncoderConfig = enc.EncoderConfig
	clone.namespaces = cloneTextPath(enc.namespaces)
	clone.emitted = enc.emitted
	clone.tokens = make([]textToken, len(enc.tokens))
	for i := range enc.tokens {
		clone.tokens[i] = textToken{
			path: cloneTextPath(enc.tokens[i].path), value: enc.tokens[i].value,
			namespace: enc.tokens[i].namespace,
		}
	}
	return clone
}

func (enc *textEncoder) Clone() Encoder { return enc.clone() }

func (enc *textEncoder) fieldPath(key string) []textPathPart {
	path := cloneTextPath(enc.namespaces)
	return append(path, textPathPart{key: key})
}

func textPathHasPrefix(path, prefix []textPathPart) bool {
	if len(prefix) > len(path) {
		return false
	}
	for i := range prefix {
		if path[i] != prefix[i] {
			return false
		}
	}
	return true
}

func (enc *textEncoder) addToken(path []textPathPart, value string) {
	// An open namespace starts as an empty object. Its marker disappears as
	// soon as a child (including another empty namespace) is added.
	for i := 0; i < len(enc.tokens); {
		if enc.tokens[i].namespace && textPathHasPrefix(path, enc.tokens[i].path) && len(path) > len(enc.tokens[i].path) {
			enc.tokens = append(enc.tokens[:i], enc.tokens[i+1:]...)
			continue
		}
		i++
	}
	enc.tokens = append(enc.tokens, textToken{path: cloneTextPath(path), value: value})
	enc.emitted++
}

func quoteTextString(s string) string {
	buf := bufferpool.Get()
	buf.AppendByte('"')
	safeAppendStringLike((*buffer.Buffer).AppendString, utf8.DecodeRuneInString, buf, s)
	buf.AppendByte('"')
	out := buf.String()
	buf.Free()
	return out
}

func quoteTextBytes(v []byte) string {
	buf := bufferpool.Get()
	buf.AppendByte('"')
	safeAppendStringLike((*buffer.Buffer).AppendBytes, utf8.DecodeRune, buf, v)
	buf.AppendByte('"')
	out := buf.String()
	buf.Free()
	return out
}

func quoteComplex(v complex128, bits int) string {
	r, i := float64(real(v)), float64(imag(v))
	s := strconv.FormatFloat(r, 'f', -1, bits)
	if i >= 0 {
		s += "+"
	}
	return quoteTextString(s + strconv.FormatFloat(i, 'f', -1, bits) + "i")
}

func textFloat(v float64, bits int) string {
	switch {
	case math.IsNaN(v):
		return `"NaN"`
	case math.IsInf(v, 1):
		return `"+Inf"`
	case math.IsInf(v, -1):
		return `"-Inf"`
	default:
		return strconv.FormatFloat(v, 'f', -1, bits)
	}
}

func (enc *textEncoder) AddArray(key string, arr ArrayMarshaler) error {
	return enc.appendArrayAt(enc.fieldPath(key), arr)
}

func (enc *textEncoder) AddObject(key string, obj ObjectMarshaler) error {
	return enc.appendObjectAt(enc.fieldPath(key), obj)
}

func (enc *textEncoder) AddBinary(key string, val []byte) {
	enc.addToken(enc.fieldPath(key), quoteTextString(base64.StdEncoding.EncodeToString(val)))
}

func (enc *textEncoder) AddByteString(key string, val []byte) {
	enc.addToken(enc.fieldPath(key), quoteTextBytes(val))
}

func (enc *textEncoder) AddBool(key string, val bool) {
	enc.addToken(enc.fieldPath(key), strconv.FormatBool(val))
}

func (enc *textEncoder) AddComplex128(key string, val complex128) {
	enc.addToken(enc.fieldPath(key), quoteComplex(val, 64))
}

func (enc *textEncoder) AddComplex64(key string, val complex64) {
	enc.addToken(enc.fieldPath(key), quoteComplex(complex128(val), 32))
}

func (enc *textEncoder) AddDuration(key string, val time.Duration) {
	enc.appendDurationAt(enc.fieldPath(key), val)
}

func (enc *textEncoder) AddFloat64(key string, val float64) {
	enc.addToken(enc.fieldPath(key), textFloat(val, 64))
}

func (enc *textEncoder) AddFloat32(key string, val float32) {
	enc.addToken(enc.fieldPath(key), textFloat(float64(val), 32))
}

func (enc *textEncoder) AddInt64(key string, val int64) {
	enc.addToken(enc.fieldPath(key), strconv.FormatInt(val, 10))
}

func (enc *textEncoder) AddString(key, val string) {
	enc.addToken(enc.fieldPath(key), quoteTextString(val))
}

func (enc *textEncoder) AddTime(key string, val time.Time) {
	enc.appendTimeAt(enc.fieldPath(key), val)
}

func (enc *textEncoder) AddUint64(key string, val uint64) {
	enc.addToken(enc.fieldPath(key), strconv.FormatUint(val, 10))
}

func (enc *textEncoder) AddReflected(key string, obj interface{}) error {
	return enc.addReflectedAt(enc.fieldPath(key), obj)
}

func (enc *textEncoder) addReflectedAt(path []textPathPart, obj interface{}) error {
	if obj == nil {
		enc.addToken(path, "null")
		return nil
	}
	if enc.reflectBuf == nil {
		enc.reflectBuf = bufferpool.Get()
		enc.reflectEnc = enc.NewReflectedEncoder(enc.reflectBuf)
	} else {
		enc.reflectBuf.Reset()
	}
	if err := enc.reflectEnc.Encode(obj); err != nil {
		return err
	}
	tokens, err := parseReflectedText(enc.reflectBuf.Bytes(), path)
	if err != nil {
		return err
	}
	for _, token := range tokens {
		enc.addToken(token.path, token.value)
	}
	return nil
}

func (enc *textEncoder) OpenNamespace(key string) {
	enc.namespaces = append(enc.namespaces, textPathPart{key: key})
	enc.addToken(enc.namespaces, "{}")
	enc.tokens[len(enc.tokens)-1].namespace = true
}

func (enc *textEncoder) AddInt(k string, v int)         { enc.AddInt64(k, int64(v)) }
func (enc *textEncoder) AddInt32(k string, v int32)     { enc.AddInt64(k, int64(v)) }
func (enc *textEncoder) AddInt16(k string, v int16)     { enc.AddInt64(k, int64(v)) }
func (enc *textEncoder) AddInt8(k string, v int8)       { enc.AddInt64(k, int64(v)) }
func (enc *textEncoder) AddUint(k string, v uint)       { enc.AddUint64(k, uint64(v)) }
func (enc *textEncoder) AddUint32(k string, v uint32)   { enc.AddUint64(k, uint64(v)) }
func (enc *textEncoder) AddUint16(k string, v uint16)   { enc.AddUint64(k, uint64(v)) }
func (enc *textEncoder) AddUint8(k string, v uint8)     { enc.AddUint64(k, uint64(v)) }
func (enc *textEncoder) AddUintptr(k string, v uintptr) { enc.AddUint64(k, uint64(v)) }

// textArrayEncoder shares its owner's ordered token stream while maintaining
// one canonical index for each Append call.
type textArrayEncoder struct {
	owner *textEncoder
	path  []textPathPart
	next  int
}

func (a *textArrayEncoder) elementPath() []textPathPart {
	path := cloneTextPath(a.path)
	path = append(path, textPathPart{array: true, index: a.next})
	a.next++
	return path
}

func (enc *textEncoder) appendArrayAt(path []textPathPart, arr ArrayMarshaler) error {
	before := enc.emitted
	a := &textArrayEncoder{owner: enc, path: path}
	err := arr.MarshalLogArray(a)
	if enc.emitted == before {
		enc.addToken(path, "[]")
	}
	return err
}

func (enc *textEncoder) appendObjectAt(path []textPathPart, obj ObjectMarshaler) error {
	before := enc.emitted
	old := enc.namespaces
	enc.namespaces = cloneTextPath(path)
	err := obj.MarshalLogObject(enc)
	enc.namespaces = old
	if enc.emitted == before {
		enc.addToken(path, "{}")
	}
	// Namespaces opened by an object marshaler are closed with that object.
	// Preserve any empty namespace leaves it produced, but don't let later
	// duplicate object paths mistake them for currently open namespaces.
	for i := range enc.tokens {
		if enc.tokens[i].namespace && textPathHasPrefix(enc.tokens[i].path, path) {
			enc.tokens[i].namespace = false
		}
	}
	return err
}

func (a *textArrayEncoder) AppendArray(v ArrayMarshaler) error {
	return a.owner.appendArrayAt(a.elementPath(), v)
}

func (a *textArrayEncoder) AppendObject(v ObjectMarshaler) error {
	return a.owner.appendObjectAt(a.elementPath(), v)
}

func (a *textArrayEncoder) AppendReflected(v interface{}) error {
	return a.owner.addReflectedAt(a.elementPath(), v)
}

func (a *textArrayEncoder) AppendBool(v bool) {
	a.owner.addToken(a.elementPath(), strconv.FormatBool(v))
}

func (a *textArrayEncoder) AppendByteString(v []byte) {
	a.owner.addToken(a.elementPath(), quoteTextBytes(v))
}

func (a *textArrayEncoder) AppendComplex128(v complex128) {
	a.owner.addToken(a.elementPath(), quoteComplex(v, 64))
}

func (a *textArrayEncoder) AppendComplex64(v complex64) {
	a.owner.addToken(a.elementPath(), quoteComplex(complex128(v), 32))
}

func (a *textArrayEncoder) AppendFloat64(v float64) {
	a.owner.addToken(a.elementPath(), textFloat(v, 64))
}

func (a *textArrayEncoder) AppendFloat32(v float32) {
	a.owner.addToken(a.elementPath(), textFloat(float64(v), 32))
}

func (a *textArrayEncoder) AppendInt64(v int64) {
	a.owner.addToken(a.elementPath(), strconv.FormatInt(v, 10))
}

func (a *textArrayEncoder) AppendString(v string) {
	a.owner.addToken(a.elementPath(), quoteTextString(v))
}

func (a *textArrayEncoder) AppendUint64(v uint64) {
	a.owner.addToken(a.elementPath(), strconv.FormatUint(v, 10))
}

func (a *textArrayEncoder) AppendDuration(v time.Duration) {
	a.owner.appendDurationAt(a.elementPath(), v)
}
func (a *textArrayEncoder) AppendTime(v time.Time) { a.owner.appendTimeAt(a.elementPath(), v) }
func (a *textArrayEncoder) AppendTimeLayout(v time.Time, layout string) {
	a.owner.addToken(a.elementPath(), quoteTextString(v.Format(layout)))
}
func (a *textArrayEncoder) AppendInt(v int)         { a.AppendInt64(int64(v)) }
func (a *textArrayEncoder) AppendInt32(v int32)     { a.AppendInt64(int64(v)) }
func (a *textArrayEncoder) AppendInt16(v int16)     { a.AppendInt64(int64(v)) }
func (a *textArrayEncoder) AppendInt8(v int8)       { a.AppendInt64(int64(v)) }
func (a *textArrayEncoder) AppendUint(v uint)       { a.AppendUint64(uint64(v)) }
func (a *textArrayEncoder) AppendUint32(v uint32)   { a.AppendUint64(uint64(v)) }
func (a *textArrayEncoder) AppendUint16(v uint16)   { a.AppendUint64(uint64(v)) }
func (a *textArrayEncoder) AppendUint8(v uint8)     { a.AppendUint64(uint64(v)) }
func (a *textArrayEncoder) AppendUintptr(v uintptr) { a.AppendUint64(uint64(v)) }

func (enc *textEncoder) runPrimitive(path []textPathPart, fn func(PrimitiveArrayEncoder), fallback string) {
	before := enc.emitted
	p := &textPrimitiveEncoder{owner: enc, path: path}
	fn(p)
	if enc.emitted == before {
		enc.addToken(path, fallback)
	}
}

type textPrimitiveEncoder struct {
	owner *textEncoder
	path  []textPathPart
}

func (p *textPrimitiveEncoder) add(v string)                  { p.owner.addToken(p.path, v) }
func (p *textPrimitiveEncoder) AppendBool(v bool)             { p.add(strconv.FormatBool(v)) }
func (p *textPrimitiveEncoder) AppendByteString(v []byte)     { p.add(quoteTextBytes(v)) }
func (p *textPrimitiveEncoder) AppendComplex128(v complex128) { p.add(quoteComplex(v, 64)) }
func (p *textPrimitiveEncoder) AppendComplex64(v complex64)   { p.add(quoteComplex(complex128(v), 32)) }
func (p *textPrimitiveEncoder) AppendFloat64(v float64)       { p.add(textFloat(v, 64)) }
func (p *textPrimitiveEncoder) AppendFloat32(v float32)       { p.add(textFloat(float64(v), 32)) }
func (p *textPrimitiveEncoder) AppendInt64(v int64)           { p.add(strconv.FormatInt(v, 10)) }
func (p *textPrimitiveEncoder) AppendString(v string)         { p.add(quoteTextString(v)) }
func (p *textPrimitiveEncoder) AppendUint64(v uint64)         { p.add(strconv.FormatUint(v, 10)) }
func (p *textPrimitiveEncoder) AppendTimeLayout(v time.Time, layout string) {
	p.add(quoteTextString(v.Format(layout)))
}
func (p *textPrimitiveEncoder) AppendInt(v int)         { p.AppendInt64(int64(v)) }
func (p *textPrimitiveEncoder) AppendInt32(v int32)     { p.AppendInt64(int64(v)) }
func (p *textPrimitiveEncoder) AppendInt16(v int16)     { p.AppendInt64(int64(v)) }
func (p *textPrimitiveEncoder) AppendInt8(v int8)       { p.AppendInt64(int64(v)) }
func (p *textPrimitiveEncoder) AppendUint(v uint)       { p.AppendUint64(uint64(v)) }
func (p *textPrimitiveEncoder) AppendUint32(v uint32)   { p.AppendUint64(uint64(v)) }
func (p *textPrimitiveEncoder) AppendUint16(v uint16)   { p.AppendUint64(uint64(v)) }
func (p *textPrimitiveEncoder) AppendUint8(v uint8)     { p.AppendUint64(uint64(v)) }
func (p *textPrimitiveEncoder) AppendUintptr(v uintptr) { p.AppendUint64(uint64(v)) }

func (enc *textEncoder) appendDurationAt(path []textPathPart, v time.Duration) {
	fallback := strconv.FormatInt(int64(v), 10)
	if enc.EncodeDuration == nil {
		enc.addToken(path, fallback)
		return
	}
	enc.runPrimitive(path, func(p PrimitiveArrayEncoder) { enc.EncodeDuration(v, p) }, fallback)
}

func (enc *textEncoder) appendTimeAt(path []textPathPart, v time.Time) {
	fallback := strconv.FormatInt(v.UnixNano(), 10)
	if enc.EncodeTime == nil {
		enc.addToken(path, fallback)
		return
	}
	enc.runPrimitive(path, func(p PrimitiveArrayEncoder) { enc.EncodeTime(v, p) }, fallback)
}

func parseReflectedText(data []byte, root []textPathPart) ([]textToken, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out []textToken
	if err := parseReflectedValue(dec, root, &out); err != nil {
		return nil, fmt.Errorf("invalid reflected JSON: %w", err)
	}
	if tok, err := dec.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("invalid reflected JSON: trailing token %v", tok)
		}
		return nil, fmt.Errorf("invalid reflected JSON: %w", err)
	}
	return out, nil
}

func parseReflectedValue(dec *json.Decoder, path []textPathPart, out *[]textToken) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			empty := true
			for dec.More() {
				empty = false
				// The decoder only yields string tokens in key position.
				name, err := dec.Token()
				if err != nil {
					return err
				}
				key, _ := name.(string)
				child := append(cloneTextPath(path), textPathPart{key: key})
				if err := parseReflectedValue(dec, child, out); err != nil {
					return err
				}
			}
			// Consume the closing brace; the decoder rejects mismatches.
			if _, err := dec.Token(); err != nil {
				return err
			}
			if empty {
				*out = append(*out, textToken{path: cloneTextPath(path), value: "{}"})
			}
			return nil
		default:
			// Token only returns a closing delimiter after More reports
			// false, so any other delimiter here opens an array.
			i := 0
			for dec.More() {
				child := append(cloneTextPath(path), textPathPart{array: true, index: i})
				if err := parseReflectedValue(dec, child, out); err != nil {
					return err
				}
				i++
			}
			// Consume the closing bracket; the decoder rejects mismatches.
			if _, err := dec.Token(); err != nil {
				return err
			}
			if i == 0 {
				*out = append(*out, textToken{path: cloneTextPath(path), value: "[]"})
			}
			return nil
		}
	case string:
		*out = append(*out, textToken{path: cloneTextPath(path), value: quoteTextString(v)})
	case json.Number:
		*out = append(*out, textToken{path: cloneTextPath(path), value: v.String()})
	case bool:
		*out = append(*out, textToken{path: cloneTextPath(path), value: strconv.FormatBool(v)})
	default:
		// The only remaining token type is nil, for a JSON null.
		*out = append(*out, textToken{path: cloneTextPath(path), value: "null"})
	}
	return nil
}

func appendEscapedTextSegment(buf *buffer.Buffer, key string) {
	for i := 0; i < len(key); i++ {
		switch key[i] {
		case '\\', '.', '[', ']':
			buf.AppendByte('\\')
		}
		buf.AppendByte(key[i])
	}
}

func appendTextPath(buf *buffer.Buffer, path []textPathPart) {
	logical := bufferpool.Get()
	wroteKey := false
	for _, part := range path {
		if part.array {
			logical.AppendByte('[')
			logical.AppendInt(int64(part.index))
			logical.AppendByte(']')
			continue
		}
		if wroteKey {
			logical.AppendByte('.')
		}
		appendEscapedTextSegment(logical, part.key)
		wroteKey = true
	}
	buf.AppendString(quoteTextString(logical.String()))
	logical.Free()
}

func (enc *textEncoder) EncodeEntry(ent Entry, fields []Field) (*buffer.Buffer, error) {
	final := _textPool.Get()
	final.EncoderConfig = enc.EncoderConfig
	if final.LevelKey != "" {
		path := final.fieldPath(final.LevelKey)
		fallback := quoteTextString(ent.Level.String())
		if final.EncodeLevel == nil {
			final.addToken(path, fallback)
		} else {
			final.runPrimitive(path, func(p PrimitiveArrayEncoder) { final.EncodeLevel(ent.Level, p) }, fallback)
		}
	}
	if final.TimeKey != "" && !ent.Time.IsZero() {
		final.AddTime(final.TimeKey, ent.Time)
	}
	if ent.LoggerName != "" && final.NameKey != "" {
		nameEncoder := final.EncodeName
		if nameEncoder == nil {
			nameEncoder = FullNameEncoder
		}
		path := final.fieldPath(final.NameKey)
		final.runPrimitive(path, func(p PrimitiveArrayEncoder) { nameEncoder(ent.LoggerName, p) }, quoteTextString(ent.LoggerName))
	}
	if ent.Caller.Defined {
		if final.CallerKey != "" {
			path := final.fieldPath(final.CallerKey)
			if final.EncodeCaller == nil {
				final.addToken(path, quoteTextString(ent.Caller.String()))
			} else {
				final.runPrimitive(path, func(p PrimitiveArrayEncoder) { final.EncodeCaller(ent.Caller, p) }, quoteTextString(ent.Caller.String()))
			}
		}
		if final.FunctionKey != "" {
			final.AddString(final.FunctionKey, ent.Caller.Function)
		}
	}
	if final.MessageKey != "" {
		final.AddString(final.MessageKey, ent.Message)
	}

	for _, tok := range enc.tokens {
		final.tokens = append(final.tokens, textToken{
			path: cloneTextPath(tok.path), value: tok.value, namespace: tok.namespace,
		})
		final.emitted++
	}
	final.namespaces = cloneTextPath(enc.namespaces)
	addFields(final, fields)
	final.namespaces = nil
	if ent.Stack != "" && final.StacktraceKey != "" {
		final.AddString(final.StacktraceKey, ent.Stack)
	}

	line := bufferpool.Get()
	for i, tok := range final.tokens {
		if i > 0 {
			line.AppendByte(' ')
		}
		appendTextPath(line, tok.path)
		line.AppendByte('=')
		line.AppendString(tok.value)
	}
	line.AppendString(final.LineEnding)
	putTextEncoder(final)
	return line, nil
}
