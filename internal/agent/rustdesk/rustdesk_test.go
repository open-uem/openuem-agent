package rustdesk

import (
	"strings"
	"testing"
)

func TestParseRustDeskIDReturnsLastNumericLine(t *testing.T) {
	output := []byte("XType: failed to connect - Error Domain=NSCocoaErrorDomain Code=4099\n" +
		"Font server protocol version mismatch (expected:5 got:0), falling back to local fonts\n" +
		"XType: unable to make a connection to the font daemon!\n" +
		"123456789\n")

	id, err := parseRustDeskID(output)
	if err != nil {
		t.Fatalf("parseRustDeskID returned an unexpected error: %v", err)
	}

	if id != "123456789" {
		t.Fatalf("expected RustDesk ID 123456789, got %q", id)
	}
}

func TestParseRustDeskIDIgnoresNonNumericNoiseAfterID(t *testing.T) {
	output := []byte("123456789\nXType: shutdown complete\n\n")

	id, err := parseRustDeskID(output)
	if err != nil {
		t.Fatalf("parseRustDeskID returned an unexpected error: %v", err)
	}

	if id != "123456789" {
		t.Fatalf("expected RustDesk ID 123456789, got %q", id)
	}
}

func TestParseRustDeskIDRejectsOutputWithoutNumericLine(t *testing.T) {
	_, err := parseRustDeskID([]byte("font daemon warning\nanother warning\n"))
	if err == nil {
		t.Fatal("expected an error when no numeric RustDesk ID is present")
	}
}

func TestRustDeskPasswordOutputSucceededFindsDoneDespiteWarnings(t *testing.T) {
	output := []byte("XType: unable to make a connection to the font daemon!\nDone!\n")

	if !rustDeskPasswordOutputSucceeded(output) {
		t.Fatal("expected password output containing Done! to be accepted")
	}
}

func TestRustDeskPasswordOutputSucceededRejectsMissingDone(t *testing.T) {
	output := []byte("XType: unable to make a connection to the font daemon!\n")

	if rustDeskPasswordOutputSucceeded(output) {
		t.Fatal("expected password output without Done! to be rejected")
	}
}

func TestRustDeskPasswordOutputSucceededRequiresDoneLine(t *testing.T) {
	output := []byte("Done! extra output\n")

	if rustDeskPasswordOutputSucceeded(output) {
		t.Fatal("expected Done! to be matched as a complete line")
	}
}

func TestParseRustDeskIDRejectsNegativeAndDecimalNoise(t *testing.T) {
	_, err := parseRustDeskID([]byte("-123\n123.4\n"))
	if err == nil || !strings.Contains(err.Error(), "RustDesk ID") {
		t.Fatalf("expected a RustDesk ID error, got %v", err)
	}
}
