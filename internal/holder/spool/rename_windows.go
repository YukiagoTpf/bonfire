//go:build windows

package spool

import (
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

type fileRenameInfo struct {
	flags          uint32
	rootDirectory  windows.Handle
	fileNameLength uint32
	fileName       [1]uint16
}

func renameSpoolFile(from, to string) error {
	fromName, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	source, err := windows.CreateFile(
		fromName,
		windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(source)

	targetPath, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	targetName, err := windows.UTF16FromString(targetPath)
	if err != nil {
		return err
	}
	targetName = targetName[:len(targetName)-1]
	var layout fileRenameInfo
	headerSize := int(unsafe.Offsetof(layout.fileName))
	buffer := make([]byte, headerSize+len(targetName)*2)
	info := (*fileRenameInfo)(unsafe.Pointer(&buffer[0]))
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.fileNameLength = uint32(len(targetName) * 2)
	copy(unsafe.Slice(&info.fileName[0], len(targetName)), targetName)
	return windows.SetFileInformationByHandle(
		source,
		windows.FileRenameInfoEx,
		&buffer[0],
		uint32(len(buffer)),
	)
}
