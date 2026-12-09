package mobile

import (
	"errors"
	"fmt"
	"testing"
)

func TestDiskFull(t *testing.T) {
	if !diskFull(fmt.Errorf("write 3.part: %w", errFullDisk)) {
		t.Fatal("a full disk was not seen as one")
	}
	if diskFull(errors.New("permission denied")) {
		t.Fatal("other errors are not")
	}
}
