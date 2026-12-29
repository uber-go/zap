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
	"encoding/base64"
	"fmt"
	"testing"

	"go.uber.org/zap/buffer"
)

func binaryFixture(n int) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i)
	}
	return data
}

func TestJSONBinaryChunkBoundaries(t *testing.T) {
	for _, spaced := range []bool{false, true} {
		for _, warm := range []bool{false, true} {
			for _, size := range []int{-1, 0, 1, 2, 3, 4, 255, 767, 768, 769, 770, 771, 1535, 1536, 1537, 4096, 65536} {
				t.Run(fmt.Sprintf("spaced=%t/warm=%t/size=%d", spaced, warm, size), func(t *testing.T) {
					var data []byte
					if size >= 0 {
						data = binaryFixture(size)
					}
					cfg := EncoderConfig{MessageKey: "msg"}
					got := newJSONEncoder(cfg, spaced)
					want := newJSONEncoder(cfg, spaced)
					got.buf.Free()
					// Use an independent pool to control the initial output capacity.
					got.buf = buffer.NewPool().Get()
					if warm {
						got.buf.AppendBytes(make([]byte, base64.StdEncoding.EncodedLen(len(data))+256))
						got.buf.Reset()
					}
					defer got.buf.Free()
					defer want.buf.Free()
					key := "binary\"\n"
					for _, enc := range []*jsonEncoder{got, want} {
						enc.AddString("before", "value")
						enc.OpenNamespace("nested")
					}
					got.AddBinary(key, data)
					want.AddString(key, base64.StdEncoding.EncodeToString(data))
					// Ensure encoding doesn't change input bytes and preserves separators.
					for i, b := range data {
						if b != byte(i) {
							t.Fatalf("input changed at byte %d", i)
						}
					}
					got.AddInt("after", 42)
					want.AddInt("after", 42)
					a, err := got.EncodeEntry(Entry{Message: "example"}, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer a.Free()
					b, err := want.EncodeEntry(Entry{Message: "example"}, nil)
					if err != nil {
						t.Fatal(err)
					}
					defer b.Free()
					if a.String() != b.String() {
						t.Fatalf("binary JSON encoding differs at size %d (got %d bytes, want %d)", size, a.Len(), b.Len())
					}
				})
			}
		}
	}
}

func BenchmarkJSONBinaryField(b *testing.B) {
	for _, size := range []int{0, 32, 256, 768, 4096, 65536, 1048576} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			enc := newJSONEncoder(EncoderConfig{MessageKey: "message"}, false)
			defer enc.buf.Free()
			fields := []Field{
				{Key: "before", Type: StringType, String: "payload"},
				{Key: "binary", Type: BinaryType, Interface: binaryFixture(size)},
				{Key: "after", Type: Int64Type, Integer: 42},
			}
			b.ReportAllocs()
			b.SetBytes(int64(size))
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				buf, err := enc.EncodeEntry(Entry{Message: "response"}, fields)
				if err != nil {
					b.Fatal(err)
				}
				buf.Free()
			}
		})
	}
}

// BenchmarkJSONBinaryColdOutput measures a fresh output buffer without reuse.
// It is a sensitivity check, not the normal pooled EncodeEntry path.
func BenchmarkJSONBinaryColdOutput(b *testing.B) {
	for _, size := range []int{32, 256, 768, 4096, 65536, 1048576} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			data := binaryFixture(size)
			p := buffer.NewPool()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				enc := jsonEncoder{buf: p.Get()}
				enc.AddBinary("binary", data)
				// Deliberately don't return this buffer to the pool.
			}
		})
	}
}
