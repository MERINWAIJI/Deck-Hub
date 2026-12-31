package main

import "testing"

func TestNight(t *testing.T) {
	t.Setenv("APPDATA", t.TempDir())
	if err := changeConfig(func(cfg *config) { cfg.Limit = 45 }); err != nil {
		t.Fatal(err)
	}
	c := &core{}
	for _, on := range []bool{true, false} {
		if _, err := c.handle("setNight", params{On: on}); err != nil {
			t.Fatal(err)
		}
		info, _ := c.handle("info", params{})
		if cfg := loadConfig(); cfg.Night != on || cfg.Limit != 45 || info.(map[string]any)["night"] != on {
			t.Fatal(cfg, info)
		}
	}
	demo := makeCore(true, "", 0)
	if _, err := demo.handle("setNight", params{On: true}); err != nil || !demo.night || loadConfig().Night {
		t.Fatal("demo isolation", err)
	}
}
