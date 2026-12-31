package main

import (
	"encoding/binary"
	"errors"
	"unsafe"
)

// Some keys of a Dell, such as mute, are no keys to Windows: the BIOS
// reports them in events of its own, which Dell's software answers.

// biosEvents hands the words of each event of the BIOS to use, until
// that fails. Windows gives them to administrators alone.
func biosEvents(use func(words []uint16)) error {
	return withWMI(`root\wmi`, func(services *comObject) error {
		lang, free := bstr("WQL")
		defer free()
		query, freeQuery := bstr("SELECT * FROM BIOSEvent")
		defer freeQuery()
		var list *comObject
		const forwardOnly, forever = 0x20, 0xffffffff
		if err := services.call(servicesNotifications, lang, query, forwardOnly|returnImmediately, 0, uintptr(unsafe.Pointer(&list))); err != nil {
			return err
		}
		defer list.release()
		list.impersonate()
		for {
			var o *comObject
			var n uint32
			if err := list.call(enumNext, forever, 1, uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&n))); err != nil {
				return err
			}
			if n == 0 || o == nil {
				return errors.New("BIOS 事件中断了")
			}
			var b []byte
			err := o.get("Data", func(v *variant) {
				var in *comObject
				if u := v.object(); u != nil && u.call(comQuery, uintptr(unsafe.Pointer(&iidWbemObject)), uintptr(unsafe.Pointer(&in))) == nil {
					in.get("Bytes", func(v *variant) { b = v.bytes() })
					in.release()
				}
			})
			o.release()
			if err != nil {
				return err
			}
			words := make([]uint16, len(b)/2)
			for i := range words {
				words[i] = binary.LittleEndian.Uint16(b[2*i:])
			}
			use(words)
		}
	})
}
