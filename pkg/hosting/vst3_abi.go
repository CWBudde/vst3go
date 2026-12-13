//go:build cgo && (amd64 || arm64) && (linux || windows || darwin)

package hosting

import (
	"fmt"
	"runtime"
	"slices"
	"sync"
	"unicode/utf16"

	"github.com/ebitengine/purego"
)

// ABI layouts and vtable slots from vst3go/include/vst3/vst3_c_api.h.
// The first three slots are FUnknown on every interface.
type vst3Object struct {
	vtable *[24]uintptr
}

type nativeClassInfo struct {
	cid         ClassID
	cardinality int32
	category    [32]byte
	name        [64]byte
}

type nativeParameterInfo struct {
	id           uint32
	title        [128]uint16
	shortTitle   [128]uint16
	units        [128]uint16
	stepCount    int32
	defaultValue float64
	unitID       int32
	flags        int32
}

const (
	queryInterface = 0
	releaseRef     = 2

	factoryCountClasses   = 4
	factoryGetClassInfo   = 5
	factoryCreateInstance = 6

	baseInitialize = 3
	baseTerminate  = 4

	componentGetControllerCID = 5
	componentSetState         = 12
	componentGetState         = 13

	controllerSetComponentState = 5
	controllerSetState          = 6
	controllerGetState          = 7
	controllerParameterCount    = 8
	controllerParameterInfo     = 9
	controllerParameterString   = 10
	controllerParseParameter    = 11
	controllerGetParameter      = 14
	controllerSetParameter      = 15

	connectionConnect    = 3
	connectionDisconnect = 4
)

var (
	unknownID         = platformID(ClassID{0, 0, 0, 0, 0, 0, 0, 0, 0xc0, 0, 0, 0, 0, 0, 0, 0x46})
	hostAppID         = platformID(ClassID{0x58, 0xe5, 0x95, 0xcc, 0xdb, 0x2d, 0x49, 0x69, 0x8b, 0x6a, 0xaf, 0x8c, 0x36, 0xa6, 0x64, 0xe5})
	componentID       = platformID(ClassID{0xe8, 0x31, 0xff, 0x31, 0xf2, 0xd5, 0x43, 0x01, 0x92, 0x8e, 0xbb, 0xee, 0x25, 0x69, 0x78, 0x02})
	controllerID      = platformID(ClassID{0xdc, 0xd7, 0xbb, 0xe3, 0x77, 0x42, 0x44, 0x8d, 0xa8, 0x74, 0xaa, 0xcc, 0x97, 0x9c, 0x75, 0x9e})
	connectionPointID = platformID(ClassID{0x70, 0xa4, 0x15, 0x6f, 0x6e, 0x6e, 0x40, 0x26, 0x98, 0x91, 0x48, 0xbf, 0xaa, 0x60, 0xd8, 0xd1})
)

// Windows uses COM GUID order for the first three fields of both class and
// interface IDs. Conversion in either direction uses the same permutation.
func platformID(id ClassID) ClassID {
	if runtime.GOOS == "windows" {
		id[0], id[1], id[2], id[3] = id[3], id[2], id[1], id[0]
		id[4], id[5] = id[5], id[4]
		id[6], id[7] = id[7], id[6]
	}
	return id
}

func nativeFunction[T any](address uintptr) T {
	var function T
	purego.RegisterFunc(&function, address)
	return function
}

func method[T any](object *vst3Object, index int) T {
	return nativeFunction[T](object.vtable[index])
}

func query(object *vst3Object, id *ClassID) *vst3Object {
	var result *vst3Object
	if method[func(*vst3Object, *ClassID, **vst3Object) int32](object, queryInterface)(object, id, &result) != 0 {
		return nil
	}
	return result
}

func release(object *vst3Object) {
	if object != nil {
		method[func(*vst3Object) uint32](object, releaseRef)(object)
	}
}

func failedCall(name string, result int32) error {
	return fmt.Errorf("%s returned VST3 result %#08x", name, uint32(result))
}

func notImplemented(result int32) bool {
	if runtime.GOOS == "windows" {
		return uint32(result) == 0x80004001
	}
	return result == 3
}

func noInterface() uintptr {
	if runtime.GOOS == "windows" {
		return 0x80004002
	}
	return ^uintptr(0)
}

var applicationVtable [24]uintptr
var application = vst3Object{vtable: &applicationVtable}

var initApplication = sync.OnceFunc(func() {
	applicationVtable[0] = purego.NewCallback(func(self *vst3Object, id *ClassID, result **vst3Object) uintptr {
		*result = nil
		if *id == unknownID || *id == hostAppID {
			*result = self
			return 0
		}
		return noInterface()
	})
	lifetime := purego.NewCallback(func(*vst3Object) uintptr { return 1 })
	applicationVtable[1], applicationVtable[2] = lifetime, lifetime
	applicationVtable[3] = purego.NewCallback(func(_ *vst3Object, name *[128]uint16) uintptr {
		*name = [128]uint16{'v', 's', 't', '3', 'g', 'o', ' ', 'H', 'o', 's', 't'}
		return 0
	})
	applicationVtable[4] = purego.NewCallback(func(_ *vst3Object, _, _ *ClassID, result **vst3Object) uintptr {
		*result = nil
		return noInterface()
	})
})

func utf16String(text []uint16) string {
	if end := slices.Index(text, 0); end >= 0 {
		text = text[:end]
	}
	return string(utf16.Decode(text))
}
