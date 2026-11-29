package page

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLimit(t *testing.T) {
	assert.Equal(t, DefaultLimit, Limit(0))
	assert.Equal(t, 5, Limit(5))
	assert.Equal(t, MaxLimit, Limit(1000))
}

func TestNew(t *testing.T) {
	more := New([]int{3, 2, 1}, 2, strconv.Itoa)
	assert.Equal(t, []int{3, 2}, more.Items)
	assert.Equal(t, "2", *more.NextCursor)

	last := New([]int{1}, 2, strconv.Itoa)
	assert.Nil(t, last.NextCursor)

	assert.NotNil(t, New[int](nil, 2, strconv.Itoa).Items)
}
