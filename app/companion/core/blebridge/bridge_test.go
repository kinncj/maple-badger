package blebridge

import "testing"

func TestWriteChunkFitsTheBadge(t *testing.T) {
	for mtu, want := range map[int]int{0: 20, 23: 20, 185: 182, 247: 244, 515: 512, 517: 512} {
		if got := writeChunk(mtu); got != want {
			t.Errorf("writeChunk(%d) = %d, want %d", mtu, got, want)
		}
	}
}
