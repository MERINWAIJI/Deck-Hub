package main

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WMI, as far as this app needs it: to call a method that answers in bytes.

var (
	ole32             = windows.NewLazySystemDLL("ole32.dll")
	oleaut32          = windows.NewLazySystemDLL("oleaut32.dll")
	coCreateInstance  = ole32.NewProc("CoCreateInstance")
	coSetProxyBlanket = ole32.NewProc("CoSetProxyBlanket")
	sysAllocString    = oleaut32.NewProc("SysAllocString")
	sysFreeString     = oleaut32.NewProc("SysFreeString")
	variantClear      = oleaut32.NewProc("VariantClear")

	clsidWbemLocator = windows.GUID{Data1: 0x4590f811, Data2: 0x1d3a, Data3: 0x11d0,
		Data4: [8]byte{0x89, 0x1f, 0x00, 0xaa, 0x00, 0x4b, 0x2e, 0x24}}
	iidWbemObject = windows.GUID{Data1: 0xdc12a681, Data2: 0x737f, Data3: 0x11cf,
		Data4: [8]byte{0x88, 0x4d, 0x00, 0xaa, 0x00, 0x4b, 0x2e, 0x24}}
	iidWbemLocator = windows.GUID{Data1: 0xdc12a687, Data2: 0x737f, Data3: 0x11cf,
		Data4: [8]byte{0x88, 0x4d, 0x00, 0xaa, 0x00, 0x4b, 0x2e, 0x24}}
)

// The methods called, by their place in the interface's table.
const (
	comQuery               = 0
	comRelease             = 2
	locatorConnectServer   = 3 // IWbemLocator
	servicesGetObject      = 6 // IWbemServices
	servicesCreateInstEnum = 18
	servicesNotifications  = 22
	servicesExecMethod     = 24
	enumNext               = 4 // IEnumWbemClassObject
	objectGet              = 4 // IWbemClassObject
	objectPut              = 5
	objectSpawnInstance    = 15
	objectGetMethod        = 19
	resultGetObject        = 3 // IWbemCallResult

	returnImmediately = 0x10
	wmiPatience       = 3000 // ms
)

// The kinds of variant used.
const (
	variantInt    = 3
	variantText   = 8
	variantObject = 13
	variantBytes  = 0x2011
)

type comObject struct{ methods *[32]uintptr }

//go:uintptrescapes
func (o *comObject) call(method int, args ...uintptr) error {
	r, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, args...)...)
	return hresult(r)
}

func (o *comObject) release() {
	if o != nil {
		o.call(comRelease)
	}
}

// impersonate lets WMI answer calls to o with the rights of this process.
func (o *comObject) impersonate() {
	const ntlm, levelCall, levelImpersonate = 10, 3, 3
	coSetProxyBlanket.Call(uintptr(unsafe.Pointer(o)), ntlm, 0, 0, levelCall, levelImpersonate, 0, 0)
}

func hresult(r uintptr) error {
	if int32(r) < 0 {
		return fmt.Errorf("WMI 错误 0x%08x", uint32(r))
	}
	return nil
}

func bstr(s string) (b uintptr, free func()) {
	p, _ := windows.UTF16PtrFromString(s)
	b, _, _ = sysAllocString.Call(uintptr(unsafe.Pointer(p)))
	return b, func() { sysFreeString.Call(b) }
}

// variant is a VARIANT. Its data may be a number, which Go must not take
// for a pointer.
type variant struct {
	kind uint16
	_    [3]uint16
	data [2]uintptr
}

func (v *variant) text() string {
	if v.kind != variantText {
		return ""
	}
	return windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&v.data)))
}

// bytes copies the bytes of a SAFEARRAY of them.
func (v *variant) bytes() []byte {
	if v.kind != variantBytes {
		return nil
	}
	return v.array()
}

// object is the COM object in v, which owns it, or nil.
func (v *variant) object() *comObject {
	if v.kind != variantObject {
		return nil
	}
	return *(**comObject)(unsafe.Pointer(&v.data))
}

// array copies the memory of a SAFEARRAY of numbers.
func (v *variant) array() []byte {
	const isArray = 0x2000
	if v.kind&isArray == 0 {
		return nil
	}
	a := *(**struct {
		dims, features uint16
		size, locks    uint32
		data           *byte
		count          uint32
	})(unsafe.Pointer(&v.data))
	if a == nil || a.dims != 1 || a.size > 8 || a.data == nil {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(a.data, a.count*a.size)...)
}

// get hands the value of field to use, which must not keep it.
func (o *comObject) get(field string, use func(v *variant)) error {
	p, err := windows.UTF16PtrFromString(field)
	if err != nil {
		return err
	}
	v := new(variant)
	if err := o.call(objectGet, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(v)), 0, 0); err != nil {
		return err
	}
	use(v)
	variantClear.Call(uintptr(unsafe.Pointer(v)))
	return nil
}

func (o *comObject) put(field string, v *variant) error {
	p, err := windows.UTF16PtrFromString(field)
	if err != nil {
		return err
	}
	return o.call(objectPut, uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(v)), 0)
}

// withWMI connects to space for work, which must not keep what it gets.
func withWMI(space string, work func(services *comObject) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const alreadyDone = syscall.Errno(1) // S_FALSE
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil && err != alreadyDone {
		return err
	}
	defer windows.CoUninitialize()

	var locator, services *comObject
	const inprocServer = 1
	r, _, _ := coCreateInstance.Call(uintptr(unsafe.Pointer(&clsidWbemLocator)), 0, inprocServer,
		uintptr(unsafe.Pointer(&iidWbemLocator)), uintptr(unsafe.Pointer(&locator)))
	if err := hresult(r); err != nil {
		return err
	}
	defer locator.release()
	name, free := bstr(space)
	defer free()
	if err := locator.call(locatorConnectServer, name, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&services))); err != nil {
		return err
	}
	defer services.release()
	services.impersonate()
	return work(services)
}

// firstInstance finds the path of the first instance of class.
func (services *comObject) firstInstance(class string) (path string, err error) {
	name, free := bstr(class)
	defer free()
	var list, o *comObject
	const forwardOnly = 0x20
	if err := services.call(servicesCreateInstEnum, name, forwardOnly|returnImmediately, 0, uintptr(unsafe.Pointer(&list))); err != nil {
		return "", err
	}
	defer list.release()
	list.impersonate()
	var n uint32
	if err := list.call(enumNext, wmiPatience, 1, uintptr(unsafe.Pointer(&o)), uintptr(unsafe.Pointer(&n))); err != nil {
		return "", err
	}
	if n == 0 {
		return "", fmt.Errorf("WMI 类 %s 没有实例", class)
	}
	defer o.release()
	err = o.get("__RELPATH", func(v *variant) { path = v.text() })
	return path, err
}

// ask calls a method of the object at path, which may be the class
// itself, and hands field of the answer to use. fill sets what the method takes.
func (services *comObject) ask(path, class, method, field string, fill func(in *comObject) error, use func(v *variant)) error {
	var about, takes, in, out, pending *comObject
	name, free := bstr(class)
	defer free()
	if err := services.call(servicesGetObject, name, 0, 0, uintptr(unsafe.Pointer(&about)), 0); err != nil {
		return err
	}
	defer about.release()
	m, err := windows.UTF16PtrFromString(method)
	if err != nil {
		return err
	}
	if err := about.call(objectGetMethod, uintptr(unsafe.Pointer(m)), 0, uintptr(unsafe.Pointer(&takes)), 0); err != nil {
		return err
	}
	defer takes.release()
	if err := takes.call(objectSpawnInstance, 0, uintptr(unsafe.Pointer(&in))); err != nil {
		return err
	}
	defer in.release()
	if err := fill(in); err != nil {
		return err
	}
	target, freeTarget := bstr(path)
	defer freeTarget()
	verb, freeVerb := bstr(method)
	defer freeVerb()
	if err := services.call(servicesExecMethod, target, verb, returnImmediately, 0, uintptr(unsafe.Pointer(in)), 0, uintptr(unsafe.Pointer(&pending))); err != nil {
		return err
	}
	defer pending.release()
	pending.impersonate()
	if err := pending.call(resultGetObject, wmiPatience, uintptr(unsafe.Pointer(&out))); err != nil {
		return err
	}
	if out == nil {
		return fmt.Errorf("WMI 方法 %s 没有回答", method)
	}
	defer out.release()
	return out.get(field, use)
}

// Dell asks the BIOS of a Dell for its temperatures. It answers
// administrators alone, and this only reads.
func (c *cli) Dell() (ts []Temp, err error) {
	const class = "DDVWmiMethodFunction"
	err = withWMI(`root\wmi`, func(services *comObject) error {
		path, err := services.firstInstance(class)
		if err != nil {
			return err
		}
		var raw []byte
		err = services.ask(path, class, "ThermalSensorInformation", "RawData", func(in *comObject) error {
			return in.put("arg2", &variant{kind: variantInt})
		}, func(v *variant) { raw = v.bytes() })
		if err != nil {
			return err
		}
		ts, err = parseDell(raw)
		return err
	})
	return ts, err
}
