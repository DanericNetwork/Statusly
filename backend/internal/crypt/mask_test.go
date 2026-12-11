package crypt

import "testing"

func TestMask(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"short", "…"},
		{"fifteen-chars!!", "…"},
		{"sk_live_51HxYzAbCdEfa1b2", "sk_live_…a1b2"},
		{"re_AbCdEfGhIjKlMnOp", "re_…MnOp"},
		{"abcdefghijklmnopqrstuvwxyz", "…wxyz"},
		{"tok-ünïcödé-sêcrêt-välüé", "…älüé"}, // prefix too long in bytes: none shown
	}
	for _, tt := range tests {
		if got := Mask(tt.in); got != tt.want {
			t.Errorf("Mask(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if tt.in != "" && !IsMasked(Mask(tt.in)) {
			t.Errorf("IsMasked(Mask(%q)) = false", tt.in)
		}
	}
}
