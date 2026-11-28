package media

import (
	"bufio"
	"errors"
	"io"
	"os"
)

// A progressive JPEG may hold any number of scans, and the decoder walks
// every block of every component a scan covers, however few bytes the scan
// takes: a 90 KB file of 6000x6000 with a few hundred empty scans keeps a
// core busy for seconds (C1). jpegCost walks the markers (never the pixels)
// first, and a file past these limits gets no thumbnail.
const (
	maxJPEGScans = 100
	// maxJPEGPasses caps the blocks all scans decode, in multiples of the
	// image's own block count (one baseline pass). Progressive encoders
	// write about 2-6 passes' worth (a DC scan over every component, then
	// AC bands per component): 3,250 progressive JPEGs from a browser cache
	// came to at most 5.3, Go's own progressive test files to 6.
	maxJPEGPasses = 16
)

var errJPEGCost = errors.New("media: jpeg has too many scans to thumbnail")

// jpegCost reports the scans in the JPEG file and the blocks they decode
// in all, plus the image's block count, reading it once from start to end.
func jpegCost(file string) (scans int, work, blocks int64, err error) {
	f, err := os.Open(file) // #nosec G304 -- our own temp file
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = f.Close() }()
	return jpegCostReader(bufio.NewReaderSize(f, 64<<10))
}

func jpegCostReader(r *bufio.Reader) (scans int, work, blocks int64, err error) {
	if a, _ := r.ReadByte(); a != 0xff {
		return 0, 0, 0, errors.New("media: not a jpeg")
	}
	if b, _ := r.ReadByte(); b != 0xd8 {
		return 0, 0, 0, errors.New("media: not a jpeg")
	}
	comp := map[byte]int64{} // component id -> its blocks
	marker := byte(0)        // a marker the entropy skip already read
	for {
		if marker == 0 {
			// Expect 0xFF, any fill 0xFFs, then the marker byte.
			c, err := r.ReadByte()
			if err != nil {
				return scans, work, blocks, nil // truncated: the decoder will say so
			}
			if c != 0xff {
				return scans, work, blocks, nil
			}
			for c == 0xff {
				if c, err = r.ReadByte(); err != nil {
					return scans, work, blocks, nil
				}
			}
			marker = c
		}
		m := marker
		marker = 0
		switch {
		case m == 0xd9: // EOI
			return scans, work, blocks, nil
		case m == 0x01 || (m >= 0xd0 && m <= 0xd7): // TEM, RSTn: no length
			continue
		}
		var lb [2]byte
		if _, err := io.ReadFull(r, lb[:]); err != nil {
			return scans, work, blocks, nil
		}
		n := int(lb[0])<<8 | int(lb[1]) - 2
		if n < 0 {
			return scans, work, blocks, nil
		}
		isSOF := m >= 0xc0 && m <= 0xcf && m != 0xc4 && m != 0xc8 && m != 0xcc
		switch {
		case isSOF || m == 0xda:
			body := make([]byte, n)
			if _, err := io.ReadFull(r, body); err != nil {
				return scans, work, blocks, nil
			}
			if isSOF {
				blocks = sofBlocks(body, comp)
				continue
			}
			scans++
			if scans > maxJPEGScans {
				return scans, work, blocks, errJPEGCost
			}
			if len(body) > 0 {
				ns := int(body[0])
				for i := 0; i < ns && 1+2*i < len(body); i++ {
					work += comp[body[1+2*i]]
				}
			}
			if blocks > 0 && work > maxJPEGPasses*blocks {
				return scans, work, blocks, errJPEGCost
			}
			// Skip the entropy-coded data: up to the next marker that is
			// not a stuffed 0xFF00 or a restart.
			for {
				c, err := r.ReadByte()
				if err != nil {
					return scans, work, blocks, nil
				}
				if c != 0xff {
					continue
				}
				for c == 0xff {
					if c, err = r.ReadByte(); err != nil {
						return scans, work, blocks, nil
					}
				}
				if c == 0x00 || (c >= 0xd0 && c <= 0xd7) {
					continue
				}
				marker = c
				break
			}
		default:
			if _, err := r.Discard(n); err != nil {
				return scans, work, blocks, nil
			}
		}
	}
}

// sofBlocks reads a frame header into comp (id -> 8x8 blocks of that
// component) and returns the frame's total blocks.
func sofBlocks(b []byte, comp map[byte]int64) int64 {
	if len(b) < 6 {
		return 0
	}
	h, w, nf := int64(b[1])<<8|int64(b[2]), int64(b[3])<<8|int64(b[4]), int(b[5])
	if len(b) < 6+3*nf {
		return 0
	}
	var hmax, vmax int64 = 1, 1
	for i := 0; i < nf; i++ {
		s := b[6+3*i+1]
		hmax, vmax = max(hmax, int64(s>>4)), max(vmax, int64(s&15))
	}
	clear(comp)
	var total int64
	for i := 0; i < nf; i++ {
		id, s := b[6+3*i], b[6+3*i+1]
		hs, vs := max(int64(s>>4), 1), max(int64(s&15), 1)
		cw := (w*hs + hmax - 1) / hmax
		ch := (h*vs + vmax - 1) / vmax
		n := ((cw + 7) / 8) * ((ch + 7) / 8)
		comp[id] = n
		total += n
	}
	return total
}
