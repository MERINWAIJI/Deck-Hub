package main

import (
	"testing"
	"time"

	"golang.org/x/sys/windows/registry"
)

// The registry is behind a method like Dell's sensors, and everyone may ask.
func TestWMI(t *testing.T) {
	const path, value = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, "DigitalProductId"
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	want, _, err := k.GetBinaryValue(value)
	if err != nil {
		t.Skip(err)
	}
	const class = "StdRegProv"
	ask := func(value string) (b []byte, err error) {
		err = withWMI(`root\cimv2`, func(services *comObject) error {
			err = services.ask(class, class, "GetBinaryValue", "uValue", func(in *comObject) error {
				for field, text := range map[string]string{"sSubKeyName": path, "sValueName": value} {
					s, free := bstr(text)
					defer free()
					if err := in.put(field, &variant{kind: variantText, data: [2]uintptr{s}}); err != nil {
						return err
					}
				}
				return nil
			}, func(v *variant) { b = v.bytes() })
			return err
		})
		return b, err
	}
	for range 20 {
		if got, err := ask(value); err != nil || string(got) != string(want) {
			t.Fatalf("%d bytes, error %v; want %d bytes", len(got), err, len(want))
		}
	}
	if got, err := ask("no such value"); err != nil || got != nil {
		t.Errorf("a value that is not there: %d bytes, error %v", len(got), err)
	}
}

// Without administrator rights, or on another make, there is no answer: that
// has to come back as an error, and soon.
func TestDellRefuses(t *testing.T) {
	if isAdmin() {
		t.Skip("run by an administrator")
	}
	start := time.Now()
	ts, err := new(cli).Dell()
	if err == nil {
		t.Errorf("got %v", ts)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	t.Log(err, time.Since(start).Round(time.Millisecond))
}
