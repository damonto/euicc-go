package lpa

import (
	"bytes"
	"crypto/x509"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/damonto/euicc-go/bertlv"
	"github.com/damonto/euicc-go/sgp22"
)

// RPMMetadataUpdate identifies an object replaced by UpdateMetadata.
// Text carries the new value of a display name or HRI server address.
// Encoded contains the full data object for applications inspecting complex updates.
type RPMMetadataUpdate struct {
	Tag     bertlv.Tag
	Text    string
	Encoded []byte
}

func (cmd *RPMCommand) decodeDetails(kind int, fields []*bertlv.TLV) error {
	if kind == 6 {
		return errLPRUnsupported
	}
	if kind == 4 {
		return cmd.decodeList(fields)
	}
	expected := 1
	if kind == 5 {
		expected = 2
	}
	if len(fields) != expected {
		return sgp22.ErrUnexpectedTag
	}
	if err := cmd.decodeICCID(fields[0]); err != nil {
		return err
	}
	if kind == 5 {
		return cmd.decodeUpdates(fields[1])
	}
	return nil
}

func (cmd *RPMCommand) decodeICCID(field *bertlv.TLV) error {
	if !hasTag(field, sgp22.TagICCID) || len(field.Value) != 10 {
		return errors.New("invalid RPM target ICCID")
	}
	id := sgp22.ICCID(field.Value).String()
	if strings.Trim(id, "0123456789") != "" {
		return errors.New("invalid BCD in RPM target ICCID")
	}
	cmd.ICCID = id
	return nil
}

func (cmd *RPMCommand) decodeList(fields []*bertlv.TLV) error {
	if len(fields) < 1 || len(fields) > 2 || !hasTag(fields[0], bertlv.ContextSpecific.Constructed(0)) || len(fields[0].Children) != 1 {
		return sgp22.ErrUnexpectedTag
	}
	criterion := fields[0].Children[0]
	if hasTag(criterion, bertlv.ContextSpecific.Primitive(0)) {
		var owner x509.OID
		if err := owner.UnmarshalBinary(criterion.Value); err != nil {
			return err
		}
		cmd.ProfileOwnerOID = owner.String()
	} else if err := cmd.decodeICCID(criterion); err != nil {
		return err
	}
	if len(fields) == 2 {
		var err error
		cmd.RequestedTags, err = rpmTags(fields[1])
		return err
	}
	return nil
}

func rpmTags(field *bertlv.TLV) ([]bertlv.Tag, error) {
	if !hasTag(field, bertlv.Application.Primitive(28)) {
		return nil, sgp22.ErrUnexpectedTag
	}
	tags := []bertlv.Tag{}
	reader := bytes.NewReader(field.Value)
	for reader.Len() != 0 {
		var tag bertlv.Tag
		if _, err := tag.ReadFrom(reader); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, nil
}

func (cmd *RPMCommand) decodeUpdates(request *bertlv.TLV) error {
	if !hasTag(request, bertlv.ContextSpecific.Constructed(42)) || len(request.Children) == 0 {
		return sgp22.ErrUnexpectedTag
	}
	seen := map[string]bool{}
	for _, field := range request.Children {
		key := string(field.Tag)
		if seen[key] {
			return errors.New("duplicate RPM metadata field")
		}
		seen[key] = true
		if hasTag(field, bertlv.Application.Primitive(28)) {
			var err error
			cmd.DeletedTags, err = rpmTags(field)
			if err != nil {
				return err
			}
			continue
		}
		update := RPMMetadataUpdate{Tag: bytes.Clone(field.Tag)}
		switch key {
		case "\x91", "\x92", "\x9b":
			if !utf8.Valid(field.Value) || key == "\x91" && utf8.RuneCount(field.Value) > 32 || key == "\x92" && utf8.RuneCount(field.Value) > 64 {
				return errors.New("invalid text in RPM metadata update")
			}
			update.Text = string(field.Value)
		case "\x94":
			if len(field.Value) > 1024 {
				return errors.New("oversize RPM profile icon")
			}
		case "\x93", "\x99", "\xbf\x22", "\xb6", "\xba", "\xbc", "\xbd", "\xbf\x20":
		default:
			return sgp22.ErrUnexpectedTag
		}
		var err error
		update.Encoded, err = field.Bytes()
		if err != nil {
			return err
		}
		cmd.MetadataUpdates = append(cmd.MetadataUpdates, update)
	}
	for _, tag := range cmd.DeletedTags {
		if seen[string(tag)] {
			return errors.New("RPM metadata field both replaced and removed")
		}
	}
	return nil
}
