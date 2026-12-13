package application

import "testing"

func TestNewGuestPasswordLength(t *testing.T) {
	for _, input := range []string{"123456", "   12345678901  ", "1234567890界"} {
		if validateGuestPassword(input) != ErrGuestPasswordTooShort {
			t.Fatal("accepted short guest password")
		}
	}
	if err := validateGuestPassword("1234567890世界"); err != nil {
		t.Fatal(err)
	}
}
