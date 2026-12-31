package main

import "errors"

// gameShift asks the BIOS whether G-mode is on. It answers administrators
// alone, and this only reads.
func gameShift() (on bool, err error) {
	const class, status = "AWCCWmiMethodFunction", 2
	err = withWMI(`root\wmi`, func(services *comObject) error {
		path, err := services.firstInstance(class)
		if err != nil {
			return err
		}
		bad := false
		err = services.ask(path, class, "GameShiftStatus", "argr", func(in *comObject) error {
			return in.put("arg2", &variant{kind: variantInt, data: [2]uintptr{status}})
		}, func(v *variant) {
			if n := int32(v.data[0]); v.kind != variantInt || n < 0 {
				bad = true
			} else {
				on = n != 0
			}
		})
		if err == nil && bad {
			err = errors.New("BIOS 没有回答")
		}
		return err
	})
	return on, err
}
