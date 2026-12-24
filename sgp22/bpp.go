package sgp22

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/damonto/euicc-go/bertlv"
)

// SegmentedBoundProfilePackage encodes the segments defined in SGP.22 §2.5.5.
func SegmentedBoundProfilePackage(bpp *bertlv.TLV) ([][]byte, error) {
	if err := ValidBoundProfilePackage(bpp); err != nil {
		return nil, err
	}
	var first bytes.Buffer
	if _, err := bpp.WriteHeaderTo(&first); err != nil {
		return nil, err
	}
	if _, err := bpp.Children[0].WriteTo(&first); err != nil {
		return nil, err
	}
	segments := [][]byte{first.Bytes()}

	for _, group := range bpp.Children[1:] {
		var header bytes.Buffer
		if _, err := group.WriteHeaderTo(&header); err != nil {
			return nil, err
		}
		blocks := group.Children
		// An 87 sequence shares its header with the first block. The 88 and
		// 86 sequences each send their header in a segment of its own.
		if blocks[0].Tag.Equal(bertlv.ContextSpecific.Primitive(7)) {
			if _, err := blocks[0].WriteTo(&header); err != nil {
				return nil, err
			}
			blocks = blocks[1:]
		}
		segments = append(segments, header.Bytes())
		for _, block := range blocks {
			data, err := block.Bytes()
			if err != nil {
				return nil, err
			}
			segments = append(segments, data)
		}
	}
	return segments, nil
}

func ValidBoundProfilePackage(bpp *bertlv.TLV) error {
	if bpp == nil || !bpp.Tag.Equal(bertlv.ContextSpecific.Constructed(54)) {
		return errors.New("invalid BoundProfilePackage")
	}
	groups := []uint64{35, 0, 1, 3}
	if bpp.First(bertlv.ContextSpecific.Constructed(2)) != nil {
		groups = []uint64{35, 0, 1, 2, 3}
	}
	if len(bpp.Children) != len(groups) {
		return errors.New("unexpected BPP group count")
	}
	for i, tag := range groups {
		group := bpp.Children[i]
		if group == nil || !group.Tag.Equal(bertlv.ContextSpecific.Constructed(tag)) {
			return fmt.Errorf("unexpected BPP group at index %d", i)
		}
		if tag == 35 {
			continue
		}
		if len(group.Children) == 0 {
			return fmt.Errorf("empty BPP group %d", tag)
		}
		childTag := []uint64{7, 8, 7, 6}[tag]
		for _, child := range group.Children {
			if child == nil || !child.Tag.Equal(bertlv.ContextSpecific.Primitive(childTag)) || len(child.Value) == 0 {
				return fmt.Errorf("invalid child in BPP group %d", tag)
			}
		}
	}
	return nil
}

// BoundMetadata reassembles the cleartext StoreMetadata command, excluding
// the eight-byte SCP03t MAC on each segment. The eUICC verifies these MACs.
func BoundMetadata(bpp *bertlv.TLV) (*bertlv.TLV, error) {
	if err := ValidBoundProfilePackage(bpp); err != nil {
		return nil, err
	}
	var data []byte
	for _, block := range bpp.First(bertlv.ContextSpecific.Constructed(1)).Children {
		if len(block.Value) <= 8 {
			return nil, errors.New("truncated StoreMetadata segment")
		}
		data = append(data, block.Value[:len(block.Value)-8]...)
	}
	var meta bertlv.TLV
	if err := meta.UnmarshalBinary(data); err != nil {
		return nil, err
	}
	if !meta.Tag.Equal(bertlv.ContextSpecific.Constructed(37)) {
		return nil, ErrUnexpectedTag
	}
	return &meta, nil
}
