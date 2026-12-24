package sgp22

import "testing"

func TestCardResourcesUnmarshalBinary(t *testing.T) {
	data := []byte{0x81, 1, 0, 0x82, 2, 0x80, 0, 0x83, 1, 0xff}
	var resources CardResources
	if err := resources.UnmarshalBinary(data); err != nil {
		t.Fatal(err)
	}
	want := CardResources{FreeNonVolatileBytes: 32768, FreeVolatileBytes: 255}
	if resources != want {
		t.Fatalf("got %+v, want %+v", resources, want)
	}

	// The first two fields are valid. A truncated third field must not
	// partially overwrite a previously decoded result.
	truncated := []byte{0x81, 1, 0, 0x82, 1, 42, 0x83, 1}
	if err := resources.UnmarshalBinary(truncated); err == nil {
		t.Fatal("accepted a truncated card resource")
	}
	if resources != want {
		t.Fatalf("failed unmarshal changed resources to %+v", resources)
	}
}
