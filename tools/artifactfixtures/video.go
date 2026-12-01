package main

import (
	"bytes"
	"encoding/binary"
)

// clipMP4 is two seconds of a moving colour field: twenty 32x32 H.264 baseline frames, every one an IDR picture made of
// I_PCM macroblocks (uncompressed samples), so no encoder is needed. It is a real MP4 that players decode.
func clipMP4() ([]byte, error) {
	const frames, fps, size = 20, 10, 32
	sps := nal(0x67, spsBits(size/16, size/16))
	pps := nal(0x68, ppsBits())
	var mdat bytes.Buffer
	sizes := make([]uint32, frames)
	for i := 0; i < frames; i++ {
		frame := nal(0x65, sliceBits(i, size/16, size/16))
		sizes[i] = uint32(4 + len(frame))
		binary.Write(&mdat, binary.BigEndian, uint32(len(frame)))
		mdat.Write(frame)
	}
	ftyp := box("ftyp", []byte("isom\x00\x00\x02\x00isomiso2avc1mp41"))
	moov := moovBox(sps, pps, sizes, size, fps)
	// stco holds the file offset of the first (only) chunk: right after ftyp, moov and the mdat header.
	offset := uint32(len(ftyp) + len(moov) + 8)
	moov = bytes.Replace(moov, []byte("\xde\xad\xbe\xef"), binary.BigEndian.AppendUint32(nil, offset), 1)
	return bytes.Join([][]byte{ftyp, moov, box("mdat", mdat.Bytes())}, nil), nil
}

type bits struct {
	buf  []byte
	cur  byte
	used int
}

func (b *bits) bit(v int) {
	b.cur = b.cur<<1 | byte(v&1)
	if b.used++; b.used == 8 {
		b.buf, b.cur, b.used = append(b.buf, b.cur), 0, 0
	}
}
func (b *bits) u(width int, v uint) {
	for i := width - 1; i >= 0; i-- {
		b.bit(int(v>>uint(i)) & 1)
	}
}
func (b *bits) ue(v uint) {
	v++
	width := 0
	for t := v; t > 1; t >>= 1 {
		width++
	}
	b.u(width, 0)
	b.u(width+1, v)
}
func (b *bits) align() {
	for b.used != 0 {
		b.bit(0)
	}
}
func (b *bits) trailing() []byte {
	b.bit(1)
	b.align()
	return b.buf
}

// nal wraps a payload in a NAL unit with emulation prevention (00 00 0x -> 00 00 03 0x).
func nal(header byte, payload []byte) []byte {
	out := []byte{header}
	zeros := 0
	for _, c := range payload {
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		out = append(out, c)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

func spsBits(wMB, hMB int) []byte {
	b := &bits{}
	b.u(8, 66) // baseline
	b.u(8, 0xC0)
	b.u(8, 30)
	b.ue(0)   // sps id
	b.ue(0)   // log2_max_frame_num_minus4
	b.ue(2)   // pic_order_cnt_type: output order is decode order
	b.ue(1)   // max_num_ref_frames
	b.u(1, 0) // gaps
	b.ue(uint(wMB - 1))
	b.ue(uint(hMB - 1))
	b.u(1, 1) // frame_mbs_only
	b.u(1, 1) // direct_8x8_inference
	b.u(1, 0) // cropping
	b.u(1, 0) // vui
	return b.trailing()
}

func ppsBits() []byte {
	b := &bits{}
	b.ue(0)
	b.ue(0)
	b.u(1, 0) // CAVLC
	b.u(1, 0)
	b.ue(0) // slice groups
	b.ue(0)
	b.ue(0)
	b.u(1, 0)
	b.u(2, 0)
	b.ue(0) // se(0) is the same code as ue(0)
	b.ue(0)
	b.ue(0)
	b.u(1, 0)
	b.u(1, 0)
	b.u(1, 0)
	return b.trailing()
}

// sliceBits is one IDR picture of I_PCM macroblocks whose colour depends on the frame and the macroblock.
func sliceBits(frame, wMB, hMB int) []byte {
	b := &bits{}
	b.ue(0)               // first_mb_in_slice
	b.ue(7)               // I slice
	b.ue(0)               // pps id
	b.u(4, 0)             // frame_num
	b.ue(uint(frame % 2)) // idr_pic_id differs between consecutive IDR pictures
	b.u(1, 0)             // no_output_of_prior_pics
	b.u(1, 0)             // long_term_reference
	b.ue(0)               // slice_qp_delta (se 0)
	for mb := 0; mb < wMB*hMB; mb++ {
		b.ue(25) // I_PCM
		b.align()
		for i := 0; i < 256; i++ {
			b.u(8, uint(40+((frame*9+mb*37+i%16*3)%180)))
		}
		for i := 0; i < 64; i++ {
			b.u(8, uint(64+(frame*11)%128))
		}
		for i := 0; i < 64; i++ {
			b.u(8, uint(192-(frame*7+mb*20)%128))
		}
	}
	return b.trailing()
}

func box(kind string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	out := binary.BigEndian.AppendUint32(nil, uint32(8+len(body)))
	return append(append(out, kind...), body...)
}
func full(kind string, version byte, flags uint32, parts ...[]byte) []byte {
	head := binary.BigEndian.AppendUint32(nil, uint32(version)<<24|flags)
	return box(kind, append([][]byte{head}, parts...)...)
}
func be32(vs ...uint32) []byte {
	var out []byte
	for _, v := range vs {
		out = binary.BigEndian.AppendUint32(out, v)
	}
	return out
}
func be16(vs ...uint16) []byte {
	var out []byte
	for _, v := range vs {
		out = binary.BigEndian.AppendUint16(out, v)
	}
	return out
}

func moovBox(sps, pps []byte, sizes []uint32, size, fps int) []byte {
	const timescale = 1000
	frames := uint32(len(sizes))
	delta := uint32(timescale / fps)
	duration := frames * delta
	matrix := be32(0x10000, 0, 0, 0, 0x10000, 0, 0, 0, 0x40000000)
	mvhd := full("mvhd", 0, 0, be32(0, 0, timescale, duration, 0x10000), be16(0x100, 0), be32(0, 0), matrix, make([]byte, 24), be32(2))
	tkhd := full("tkhd", 0, 7, be32(0, 0, 1, 0, duration), be32(0, 0), be16(0, 0, 0, 0), matrix, be32(uint32(size)<<16, uint32(size)<<16))
	mdhd := full("mdhd", 0, 0, be32(0, 0, timescale, duration), be16(0x55c4, 0))
	hdlr := full("hdlr", 0, 0, be32(0), []byte("vide"), be32(0, 0, 0), []byte("VideoHandler\x00"))
	avcc := box("avcC", []byte{1, 66, 0xC0, 30, 0xFF, 0xE1}, be16(uint16(len(sps))), sps, []byte{1}, be16(uint16(len(pps))), pps)
	avc1 := box("avc1", make([]byte, 6), be16(1), make([]byte, 16), be16(uint16(size), uint16(size)), be32(0x480000, 0x480000, 0), be16(1), make([]byte, 32), be16(0x18, 0xFFFF), avcc)
	stsd := full("stsd", 0, 0, be32(1), avc1)
	stts := full("stts", 0, 0, be32(1, frames, delta))
	stsc := full("stsc", 0, 0, be32(1, 1, frames, 1))
	stszBody := be32(0, frames)
	for _, s := range sizes {
		stszBody = binary.BigEndian.AppendUint32(stszBody, s)
	}
	stbl := box("stbl", stsd, stts, stsc, full("stsz", 0, 0, stszBody), full("stco", 0, 0, be32(1), []byte("\xde\xad\xbe\xef")))
	dinf := box("dinf", full("dref", 0, 0, be32(1), full("url ", 0, 1)))
	minf := box("minf", full("vmhd", 0, 1, be16(0, 0, 0, 0)), dinf, stbl)
	trak := box("trak", tkhd, box("mdia", mdhd, hdlr, minf))
	return box("moov", mvhd, trak)
}
