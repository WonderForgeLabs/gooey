package grpc

import (
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/WonderForgeLabs/gooey/control"
	controlv1 "github.com/WonderForgeLabs/gooey/grpc/gen/gooey/control/v1"
	"github.com/WonderForgeLabs/gooey/render"
)

// TestAnImageWithNoBytesRoundTripsToNoImage — encode and decode must be
// inverses, and for KindImage they were not.
//
// valueToProto emits ImageBytesOf(v.Image) for KindImage, which is empty in
// two ordinary cases: the value carries no image at all, and the image was
// built in-process so it never had source bytes to keep. Both came back
// through valueFromProto, were handed to the decoder anyway, and produced
// InvalidArgument "image bytes did not decode" followed by a list of the
// host's formats — a malformed-file answer about a value this same server
// had just serialized a moment earlier.
//
// This is an INTERNAL test (package grpc) because the converters are
// unexported and the round trip is exactly the pair being asserted; going
// through the RPC surface would test the transport as well and would not
// pin the asymmetry to the two functions that had it.
func TestAnImageWithNoBytesRoundTripsToNoImage(t *testing.T) {
	tv := valueToProto(control.ImageValue(nil))
	if tv == nil {
		t.Fatal("a KindImage value did not encode at all")
	}
	got, err := valueFromProto(tv)
	if err != nil {
		t.Fatalf("an image with no source bytes failed to decode: %v\n"+
			"encode and decode must be inverses, and this value came straight "+
			"out of valueToProto", err)
	}
	if got.Kind != control.KindImage {
		t.Errorf("kind = %v, want KindImage", got.Kind)
	}
	if got.Image != nil {
		t.Errorf("image = %v, want nil — there were no bytes to build one from", got.Image)
	}
}

// TestAColorKeepsItsAlphaOnTheWire is #776: a color with an alpha, read over
// the wire and written back, came back opaque.
//
// The fully clear one is the end the field could be read backwards at, and
// the opaque one is what a peer without the field sends.
func TestAColorKeepsItsAlphaOnTheWire(t *testing.T) {
	for _, tc := range []struct {
		c    render.Color
		wire uint32
	}{
		{render.ARGB(64, 1, 2, 3), 191},
		{render.ARGB(0, 1, 2, 3), 255},
		{render.RGB(1, 2, 3), 0},
		{render.Color{}, 0},
	} {
		tv := valueToProto(control.ColorValue(tc.c))
		if got := tv.GetColorValue().GetTransparency(); got != tc.wire {
			t.Errorf("%+v is sent with transparency %d, want %d", tc.c, got, tc.wire)
		}
		got, err := valueFromProto(tv)
		if err != nil || got.Color != tc.c {
			t.Errorf("%+v came back as %+v (%v)", tc.c, got.Color, err)
		}
	}
	old := &controlv1.Color{Set: true, Red: 1}
	if got, err := colorFromProto(old); err != nil || got.Alpha() != 255 {
		t.Errorf("a color from a peer without the field has alpha %d (%v), want 255", got.Alpha(), err)
	}
}

// A channel is 8 bits in the app and 32 on the wire. One that does not fit
// is refused, as other input that names no value is, and does not wrap
// round to another color.
func TestAColorChannelOver255IsRefused(t *testing.T) {
	for name, c := range map[string]*controlv1.Color{
		"red":          {Set: true, Red: 300},
		"green":        {Set: true, Green: 256},
		"blue":         {Set: true, Blue: 1 << 31},
		"transparency": {Set: true, Transparency: 256},
	} {
		v, err := valueFromProto(&controlv1.TypedValue{Kind: &controlv1.TypedValue_ColorValue{ColorValue: c}})
		if err == nil {
			t.Errorf("%v was taken as %+v", c, v.Color)
			continue
		}
		wantCode(t, err, codes.InvalidArgument, name)
	}

	// An act of an attached session is refused with the same code.
	at := attach(t, newHarness(t), &controlv1.Subscription{})
	at.welcome()
	at.act(1, &controlv1.Act{Act: &controlv1.Act_SetProperty{SetProperty: &controlv1.SetPropertyRequest{
		Name:  "Note",
		Value: &controlv1.TypedValue{Kind: &controlv1.TypedValue_ColorValue{ColorValue: &controlv1.Color{Set: true, Red: 300}}},
	}}})
	r := awaitResult(t, at, 1)
	if want := "the color's red is 300; it goes from 0 to 255"; codes.Code(r.GetCode()) != codes.InvalidArgument || r.GetMessage() != want {
		t.Errorf("the act answered %v %q, want InvalidArgument %q", codes.Code(r.GetCode()), r.GetMessage(), want)
	}
}

// TestGenuinelyBadImageBytesAreStillRejected is the discrimination half.
//
// The fix above makes the EMPTY case legal, and an over-broad version of it
// — treating any decode failure as "no picture" — would swallow real
// corruption and hand the app a blank image with no error. Non-empty bytes
// that decode to nothing must still be an error.
func TestGenuinelyBadImageBytesAreStillRejected(t *testing.T) {
	tv := valueToProto(control.DecodedImageValue(nil, []byte("this is not an image")))
	if tv == nil {
		t.Fatal("did not encode")
	}
	if _, err := valueFromProto(tv); err == nil {
		t.Error("undecodable bytes were accepted; only the EMPTY case means " +
			"\"no picture\", and corruption must still be reported")
	}
}

// TestRecordsRoundTripTypedValue: records encode outbound with nested
// fields intact, and the same value is refused inbound.
func TestRecordsRoundTripTypedValue(t *testing.T) {
	in := control.RecordsValue([]map[string]control.Value{
		{"Name": control.StringValue("a"), "N": control.IntValue(7), "On": control.BoolValue(true)},
		{},
		{"F": control.FloatValue(2.5), "J": control.JSONValue([]byte(`{"x":1}`))},
	})
	tv := valueToProto(in)
	if tv == nil || tv.GetRecordsValue() == nil {
		t.Fatalf("a KindRecords value did not encode as records_value: %v", tv)
	}
	rows := tv.GetRecordsValue().GetRows()
	if len(rows) != 3 || rows[0].GetFields()["N"].GetIntValue() != 7 || rows[2].GetFields()["F"].GetFloatValue() != 2.5 {
		t.Fatalf("encoded rows = %v", rows)
	}
	if kindFromProto(kindToProto(control.KindRecords)) != control.KindRecords {
		t.Fatal("KindRecords does not round-trip through ValueKind")
	}
	if _, err := valueFromProto(tv); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("inbound records = %v, want InvalidArgument naming read-only", err)
	}
}

// TestInboundNestedRecordsAreRefusedUndecoded: a records value nested
// deep, holding bytes that would not decode as an image, is refused for
// being records, not for anything inside it.
func TestInboundNestedRecordsAreRefusedUndecoded(t *testing.T) {
	inner := &controlv1.TypedValue{Kind: &controlv1.TypedValue_ImageBytes{ImageBytes: []byte("not an image")}}
	for i := 0; i < 1000; i++ {
		inner = &controlv1.TypedValue{Kind: &controlv1.TypedValue_RecordsValue{RecordsValue: &controlv1.Records{
			Rows: []*controlv1.Record{{Fields: map[string]*controlv1.TypedValue{"f": inner}}},
		}}}
	}
	_, err := valueFromProto(inner)
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "read-only") || strings.Contains(err.Error(), "decode") {
		t.Fatalf("nested inbound records = %v, want the read-only refusal and no decode attempt", err)
	}
}
