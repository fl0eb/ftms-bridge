package main

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// patchImage picks the patch for this ROM from a "Realtech" epatch file
// (format as in Linux btrtl.c).
func patchImage(fw, cfg []byte, rom byte) ([]byte, error) {
	if len(fw) < 14 || string(fw[:8]) != "Realtech" {
		return nil, errors.New("unknown firmware format")
	}
	n := int(binary.LittleEndian.Uint16(fw[12:14]))
	if len(fw) < 14+8*n {
		return nil, errors.New("firmware truncated")
	}
	for i := 0; i < n; i++ {
		if int(binary.LittleEndian.Uint16(fw[14+2*i:])) != int(rom)+1 {
			continue
		}
		size := int(binary.LittleEndian.Uint16(fw[14+2*n+2*i:]))
		off := int(binary.LittleEndian.Uint32(fw[14+4*n+4*i:]))
		if size < 4 || off < 0 || off+size > len(fw) {
			return nil, errors.New("patch outside file")
		}
		img := append([]byte{}, fw[off:off+size-4]...)
		return append(append(img, fw[8:12]...), cfg...), nil
	}
	return nil, fmt.Errorf("no patch for ROM version %d", rom)
}

func download(h *HCI, img []byte) error {
	const frag = 252
	count := len(img)/frag + 1
	j := 0
	for i := 0; i < count; i++ {
		index := byte(j)
		j++
		if index == 0x7F {
			j = 1
		}
		end := (i + 1) * frag
		if i == count-1 {
			index |= 0x80
			end = len(img)
		}
		if _, err := h.Command(0xFC20, append([]byte{index}, img[i*frag:end]...)); err != nil {
			return fmt.Errorf("fragment %d/%d: %w", i+1, count, err)
		}
	}
	return nil
}
