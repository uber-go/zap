// Copyright (c) 2016 Uber Technologies, Inc.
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
	"io"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFieldHookWithOwnsContext(t *testing.T) {
	// Deliberately leave spare capacity so plain append can replace another child's field.
	fields := make([]Field, 1, 4)
	fields[0] = Field{Key: "parent", Type: Int64Type, Integer: 1}
	parent := &hookedWithFields{Core: NewNopCore(), fields: fields}
	leftField := Field{Key: "left", Type: Int64Type, Integer: 2}
	rightField := Field{Key: "right", Type: Int64Type, Integer: 3}
	left := parent.With([]Field{leftField}).(*hookedWithFields)
	right := parent.With([]Field{rightField}).(*hookedWithFields)
	empty := parent.With(nil).(*hookedWithFields)
	assert.NotSame(t, &parent.fields[0], &empty.fields[0])
	require.Len(t, left.fields, 2)
	require.Len(t, right.fields, 2)
	assert.NotSame(t, &parent.fields[0], &left.fields[0])
	assert.NotSame(t, &left.fields[0], &right.fields[0])
	assert.Equal(t, []Field{fields[0], leftField}, left.fields)
	assert.Equal(t, []Field{fields[0], rightField}, right.fields)
}

func TestFieldHookDoesNotRunForRejectedTeeBranch(t *testing.T) {
	entry := Entry{Level: InfoLevel, Message: "written by the sibling only"}
	enabled := NewCore(NewJSONEncoder(EncoderConfig{}), AddSync(io.Discard), InfoLevel)
	called := 0
	rejected := RegisterHooksWithFields(NewNopCore(), func(Entry, []Field) error {
		called++
		return nil
	})
	checked := NewTee(enabled, rejected).Check(entry, nil)
	require.NotNil(t, checked)
	checked.Write()
	assert.Zero(t, called)
}
