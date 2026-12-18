package boundudp

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

func bindInterface(fd uintptr, id string) error {
	guid, err := windows.GUIDFromString(id)
	if err != nil {
		return err
	}
	var table *windows.MibIfTable2
	if err := windows.GetIfTable2Ex(windows.MibIfTableNormal, &table); err != nil {
		return err
	}
	defer windows.FreeMibTable(unsafe.Pointer(table))
	rows := unsafe.Slice(&table.Table[0], table.NumEntries)
	for i := range rows {
		row := &rows[i]
		if row.InterfaceGuid == guid && row.InterfaceIndex != 0 {
			var index [4]byte
			binary.BigEndian.PutUint32(index[:], row.InterfaceIndex)
			const ipUnicastIF = 31 // ws2ipdef.h, DWORD in network byte order
			return windows.SetsockoptInt(windows.Handle(fd), windows.IPPROTO_IP, ipUnicastIF, int(binary.NativeEndian.Uint32(index[:])))
		}
	}
	return fmt.Errorf("selected interface %q is unavailable", id)
}

const AddressInUse = windows.WSAEADDRINUSE
