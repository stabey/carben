package nodesync

import (
	"encoding/binary"
	"reflect"
	"testing"
	"unicode/utf16"
)

func encodeUTF16LE(s string, bom bool) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(u)*2+2)
	if bom {
		out = append(out, 0xff, 0xfe)
	}
	var buf [2]byte
	for _, r := range u {
		binary.LittleEndian.PutUint16(buf[:], r)
		out = append(out, buf[:]...)
	}
	return out
}

func TestParseWSLDistros(t *testing.T) {
	want := []string{"Ubuntu-24.04", "Debian", "Arch"}
	raw := "Ubuntu-24.04\r\ndocker-desktop\r\nDebian\r\ndocker-desktop-data\r\nArch\r\nUbuntu-24.04\r\n"

	for name, data := range map[string][]byte{
		"utf8":            []byte(raw),
		"utf8-bom":        append([]byte("\ufeff"), raw...),
		"utf16le":         encodeUTF16LE(raw, false),
		"utf16le-bom":     encodeUTF16LE(raw, true),
		"empty":           nil,
		"no-distro-msg":   encodeUTF16LE("Windows Subsystem for Linux has no installed distributions.\r\n", false),
		"only-docker":     encodeUTF16LE("docker-desktop\r\ndocker-desktop-data\r\n", true),
	} {
		got := parseWSLDistros(data)
		exp := want
		if name == "empty" || name == "no-distro-msg" || name == "only-docker" {
			exp = []string{}
		}
		if !reflect.DeepEqual(got, exp) {
			t.Errorf("%s: got %#v, want %#v", name, got, exp)
		}
	}
}

func TestDecodeWSLText(t *testing.T) {
	msg := "没有具有所提供名称的分发。\r\n"
	if got := decodeWSLText(encodeUTF16LE(msg, false)); got != msg {
		t.Errorf("utf16le = %q, want %q", got, msg)
	}
	if got := decodeWSLText(encodeUTF16LE(msg, true)); got != msg {
		t.Errorf("utf16le bom = %q, want %q", got, msg)
	}
}

func TestWSLArgs(t *testing.T) {
	if got, want := wslArgs("Ubuntu"), []string{"-d", "Ubuntu", "--cd", "~", "--exec", "sh", "-s"}; !reflect.DeepEqual(got, want) {
		t.Errorf("plain = %#v, want %#v", got, want)
	}
	if got, want := wslArgs("dev@Ubuntu-24.04"), []string{"-d", "Ubuntu-24.04", "-u", "dev", "--cd", "~", "--exec", "sh", "-s"}; !reflect.DeepEqual(got, want) {
		t.Errorf("with user = %#v, want %#v", got, want)
	}
}
