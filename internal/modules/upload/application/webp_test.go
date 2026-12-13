package application

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// Construct ordinary RIFF chunks, including the required padding for odd sizes.
func webPChunk(kind string, payload []byte) []byte {
	b := binary.LittleEndian.AppendUint32([]byte(kind), uint32(len(payload)))
	b = append(b, payload...)
	if len(payload)%2 != 0 {
		b = append(b, 0)
	}
	return b
}

func webPImage(chunks ...[]byte) []byte {
	data := append([]byte("WEBP"), bytes.Join(chunks, nil)...)
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(data))), data...)
}

func TestWebPMetadataDimensions(t *testing.T) {
	for name, data := range map[string][]byte{
		"extended":               webPImage(webPChunk("VP8X", []byte{0, 0, 0, 0, 1, 0, 0, 2, 0, 0})),
		"lossy":                  webPImage(webPChunk("VP8 ", []byte{0, 0, 0, 0x9d, 1, 0x2a, 2, 0, 3, 0})),
		"lossless with metadata": webPImage(webPChunk("XMP ", []byte("abc")), webPChunk("VP8L", []byte{0x2f, 1, 0x80, 0, 0})),
	} {
		t.Run(name, func(t *testing.T) {
			w, h, err := decodeWebPDimensions(bytes.NewReader(data))
			if err != nil || w != 2 || h != 3 {
				t.Fatalf("got %dx%d, %v; want 2x3", w, h, err)
			}
		})
	}
}

func TestWebPRejectsIncompleteChunks(t *testing.T) {
	image := webPImage(webPChunk("VP8X", make([]byte, 10)))
	for name, data := range map[string][]byte{
		"short file":            image[:len(image)-1],
		"short image header":    webPImage(webPChunk("VP8X", make([]byte, 8))),
		"truncated image block": webPImage(webPChunk("VP8X", make([]byte, 12))[:18]),
		"missing padding":       webPImage(webPChunk("VP8L", []byte{0x2f, 0, 0, 0, 0})[:13]),
		"metadata only":         webPImage(webPChunk("XMP ", []byte("abc"))),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := decodeWebPDimensions(bytes.NewReader(data)); err == nil {
				t.Fatal("expected invalid image to be rejected")
			}
		})
	}
}
