package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	aclRevision                       = 2
	aclRevisionDS                     = 4
	maxACLSize                        = 0xFFF8
	maxACEPosition                    = 0xFFFFFFFF
	selfRelativeSDHeaderSize          = 20
	sidRevision                       = 1
	sidMaxSubAuthorities              = 15
	minSIDSize                        = 8
	maxFileNameInfoBytes              = 65536 + 4
	accessDeniedObjectAceType         = 6
	accessDeniedCallbackAceType       = 10
	accessDeniedCallbackObjectAceType = 12
	fileDeleteChild                   = 0x00000040
	fileAllAccess                     = windows.STANDARD_RIGHTS_ALL |
		windows.FILE_READ_DATA | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA |
		windows.FILE_READ_EA | windows.FILE_WRITE_EA | windows.FILE_EXECUTE |
		fileDeleteChild | windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_ATTRIBUTES
	ownerInheritFlags = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
)

var (
	advapi32DLL       = windows.NewLazySystemDLL("advapi32.dll")
	procInitializeAcl = advapi32DLL.NewProc("InitializeAcl")
	procAddAce        = advapi32DLL.NewProc("AddAce")
	procIsValidAcl    = advapi32DLL.NewProc("IsValidAcl")
)

type ownerAccess struct {
	sid    *windows.SID
	dirACL *windows.ACL
	dirACE *windows.ACCESS_ALLOWED_ACE
	fileSD *windows.SECURITY_DESCRIPTOR
}

var privateDirOwner struct {
	sync.Mutex
	cached *ownerAccess
}

func currentOwnerAccess() (*ownerAccess, error) {
	privateDirOwner.Lock()
	defer privateDirOwner.Unlock()
	if privateDirOwner.cached != nil {
		return privateDirOwner.cached, nil
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil || user == nil || user.User.Sid == nil {
		if err == nil {
			err = errors.New("missing token user SID")
		}
		return nil, fmt.Errorf("Cannot determine the local account: %w", err)
	}
	sid, err := user.User.Sid.Copy()
	if err != nil {
		return nil, fmt.Errorf("Cannot determine the local account: %w", err)
	}
	var pinner runtime.Pinner
	pinner.Pin(sid)
	defer pinner.Unpin()
	trustee := windows.TRUSTEE{
		TrusteeForm:  windows.TRUSTEE_IS_SID,
		TrusteeType:  windows.TRUSTEE_IS_USER,
		TrusteeValue: windows.TrusteeValueFromSID(sid),
	}
	dirEntries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee:           trustee,
		},
	}
	dirACL, err := windows.ACLFromEntries(dirEntries, nil)
	if err != nil || dirACL == nil {
		if err == nil {
			err = errors.New("empty owner ACL")
		}
		return nil, fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	var dirACE *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dirACL, 0, &dirACE); err != nil || dirACE == nil {
		if err == nil {
			err = errors.New("missing owner ACE")
		}
		return nil, fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	fileEntries := []windows.EXPLICIT_ACCESS{
		{
			AccessPermissions: fileAllAccess,
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.NO_INHERITANCE,
			Trustee:           trustee,
		},
	}
	fileSD, err := windows.BuildSecurityDescriptor(nil, nil, fileEntries, nil, nil)
	if err != nil || fileSD == nil {
		if err == nil {
			err = errors.New("empty file security descriptor")
		}
		return nil, fmt.Errorf("Cannot protect the private file: %w", err)
	}
	if err := fileSD.SetControl(windows.SE_DACL_PROTECTED, windows.SE_DACL_PROTECTED); err != nil {
		return nil, fmt.Errorf("Cannot protect the private file: %w", err)
	}
	cached := &ownerAccess{sid: sid, dirACL: dirACL, dirACE: dirACE, fileSD: fileSD}
	privateDirOwner.cached = cached
	return cached, nil
}

func extendedWinPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) {
		return path
	}
	clean := filepath.Clean(path)
	abs, err := filepath.Abs(clean)
	if err != nil || len(abs) < 248 {
		return clean
	}
	if after, ok := strings.CutPrefix(abs, `\\`); ok {
		return `\\?\UNC\` + after
	}
	return `\\?\` + abs
}

func isVolumeRootPath(path string) bool {
	if strings.TrimSpace(path) == "" {
		return true
	}
	candidate := path
	if !strings.HasPrefix(path, `\\?\`) {
		clean := filepath.Clean(path)
		if abs, err := filepath.Abs(clean); err == nil {
			candidate = abs
		} else {
			candidate = clean
		}
	}
	if vol := filepath.VolumeName(candidate); vol != "" {
		rest := strings.Trim(candidate[len(vol):], `\/`)
		if rest == "" {
			return true
		}
	}
	return filepath.Dir(candidate) == candidate
}

func queryHandleFileName(handle windows.Handle) (string, error) {
	buf := make([]uint32, 128)
	for {
		byteCap := len(buf) * 4
		err := windows.GetFileInformationByHandleEx(handle, windows.FileNameInfo, (*byte)(unsafe.Pointer(&buf[0])), uint32(byteCap))
		if err == nil {
			break
		}
		if !errors.Is(err, windows.ERROR_MORE_DATA) {
			return "", err
		}
		need := byteCap * 2
		if nameBytes := int(buf[0]); nameBytes > 0 && nameBytes+4 > need {
			need = nameBytes + 4
		}
		if need > maxFileNameInfoBytes {
			if byteCap >= maxFileNameInfoBytes {
				return "", errors.New("directory name exceeds Windows path limit")
			}
			need = maxFileNameInfoBytes
		}
		buf = make([]uint32, (need+3)/4)
	}
	nameBytes := buf[0]
	if nameBytes%2 != 0 || uint64(4)+uint64(nameBytes) > uint64(len(buf)*4) {
		return "", errors.New("malformed file name info")
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(&buf[1])), nameBytes/2)), nil
}

func isRemoteHandle(handle windows.Handle) bool {
	var buf [64]uint32
	err := windows.GetFileInformationByHandleEx(handle, windows.FileRemoteProtocolInfo, (*byte)(unsafe.Pointer(&buf[0])), uint32(len(buf)*4))
	return err == nil || errors.Is(err, windows.ERROR_MORE_DATA)
}

func isVolumeRootHandle(handle windows.Handle) (bool, error) {
	name, err := queryHandleFileName(handle)
	if err != nil {
		return false, err
	}
	trimmed := strings.Trim(name, `\`)
	if trimmed == "" {
		return true, nil
	}
	if !isRemoteHandle(handle) {
		return false, nil
	}
	rawParts := strings.Split(trimmed, `\`)
	parts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		if part == "" {
			continue
		}
		if len(parts) == 0 && strings.HasPrefix(part, ";") {
			continue
		}
		parts = append(parts, part)
	}
	return len(parts) <= 2, nil
}

func requirePersistentACLs(handle windows.Handle) error {
	var fsFlags uint32
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, &fsFlags, nil, 0); err != nil {
		return err
	}
	if fsFlags&windows.FILE_PERSISTENT_ACLS == 0 {
		return errors.New("filesystem does not support persistent ACLs")
	}
	return nil
}

// Why: Keep one followed directory handle open across attribute verification, ACL read, and ACL write so target identity cannot change mid-operation and drive-letterless or restricted SMB paths never require normalized DOS path lookup.
func openDirectoryForACL(path string) (windows.Handle, error) {
	ptr, err := windows.UTF16PtrFromString(extendedWinPath(path))
	if err != nil {
		return 0, err
	}
	var handle windows.Handle
	for attempt := 0; ; attempt++ {
		handle, err = windows.CreateFile(
			ptr,
			windows.READ_CONTROL|windows.WRITE_DAC,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS,
			0,
		)
		if err == nil {
			break
		}
		if !isTransientACLError(err) || attempt >= len(replaceRetryDelays) {
			return 0, err
		}
		time.Sleep(replaceRetryDelays[attempt])
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		_ = windows.CloseHandle(handle)
		return 0, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		_ = windows.CloseHandle(handle)
		return 0, errors.New("target is not a directory")
	}
	isRoot, err := isVolumeRootHandle(handle)
	if err != nil {
		_ = windows.CloseHandle(handle)
		return 0, err
	}
	if isRoot {
		_ = windows.CloseHandle(handle)
		return 0, errors.New("cannot protect a volume root")
	}
	if err := requirePersistentACLs(handle); err != nil {
		_ = windows.CloseHandle(handle)
		return 0, err
	}
	return handle, nil
}

func isValidACL(acl *windows.ACL) bool {
	if acl == nil {
		return false
	}
	r1, _, _ := procIsValidAcl.Call(uintptr(unsafe.Pointer(acl)))
	return r1 != 0
}

func isExplicitDenyACE(aceType uint8) bool {
	switch aceType {
	case windows.ACCESS_DENIED_ACE_TYPE, accessDeniedObjectAceType, accessDeniedCallbackAceType, accessDeniedCallbackObjectAceType:
		return true
	default:
		return false
	}
}

func validateDACLBounds(existing *windows.SECURITY_DESCRIPTOR, dacl *windows.ACL) (uintptr, uintptr, error) {
	sdBase := uintptr(unsafe.Pointer(existing))
	sdLen := uintptr(existing.Length())
	if sdLen < selfRelativeSDHeaderSize {
		return 0, 0, errors.New("truncated security descriptor")
	}
	aclBase := uintptr(unsafe.Pointer(dacl))
	if aclBase%4 != 0 || aclBase < sdBase+selfRelativeSDHeaderSize || aclBase-sdBase > sdLen {
		return 0, 0, errors.New("malformed DACL address")
	}
	rem := sdLen - (aclBase - sdBase)
	if rem < unsafe.Sizeof(windows.ACL{}) {
		return 0, 0, errors.New("truncated DACL header")
	}
	hdr := unsafe.Slice((*byte)(unsafe.Pointer(dacl)), unsafe.Sizeof(windows.ACL{}))
	aclRev := hdr[0]
	aclSize := uintptr(hdr[2]) | uintptr(hdr[3])<<8
	if aclSize < unsafe.Sizeof(windows.ACL{}) || aclSize%4 != 0 || aclSize > rem {
		return 0, 0, errors.New("invalid DACL size")
	}
	if aclRev != aclRevision && aclRev != aclRevisionDS {
		return 0, 0, errors.New("unsupported DACL revision")
	}
	if !isValidACL(dacl) {
		return 0, 0, errors.New("invalid DACL")
	}
	return aclBase, aclSize, nil
}

func validateAllowACESID(ace *windows.ACCESS_ALLOWED_ACE, aceSize uintptr) (*windows.SID, error) {
	sidOffset := unsafe.Offsetof(ace.SidStart)
	if aceSize < sidOffset+minSIDSize {
		return nil, errors.New("truncated allow ACE")
	}
	sidBuf := unsafe.Slice((*byte)(unsafe.Pointer(&ace.SidStart)), aceSize-sidOffset)
	if sidBuf[0] != sidRevision || sidBuf[1] > sidMaxSubAuthorities {
		return nil, errors.New("invalid ACE SID")
	}
	sidLen := uintptr(minSIDSize) + uintptr(sidBuf[1])*4
	if sidOffset+sidLen > aceSize {
		return nil, errors.New("truncated ACE SID")
	}
	aceSID := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !aceSID.IsValid() || uintptr(aceSID.Len()) != sidLen {
		return nil, errors.New("invalid ACE SID")
	}
	return aceSID, nil
}

// Why: Match icacls /inheritance:r /grant:r on the open directory handle using bounds-checked binary Win32 ACL operations; fail closed on malformed or noncanonical explicit DACLs instead of silently reordering ACEs.
func buildProtectedDACL(handle windows.Handle, owner *ownerAccess) (backing []uint32, dacl *windows.ACL, alreadyProtected bool, err error) {
	existing, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return nil, nil, false, err
	}
	if existing == nil {
		return nil, nil, false, errors.New("missing security descriptor")
	}
	defer runtime.KeepAlive(existing)

	control, _, err := existing.Control()
	if err != nil {
		return nil, nil, false, err
	}
	if control&windows.SE_SELF_RELATIVE == 0 {
		return nil, nil, false, errors.New("expected self-relative security descriptor")
	}
	existingDACL, defaulted, err := existing.DACL()
	if err != nil && !errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) {
		return nil, nil, false, err
	}

	var retainedACEs []*windows.ACCESS_ALLOWED_ACE
	hasInherited := false
	seenExplicitNonDeny := false
	ownerGrants := 0
	exactOwnerGrant := false
	if err == nil && existingDACL != nil {
		aclBase, aclSize, err := validateDACLBounds(existing, existingDACL)
		if err != nil {
			return nil, nil, false, err
		}
		offset := unsafe.Sizeof(windows.ACL{})
		for i := uint32(0); i < uint32(existingDACL.AceCount); i++ {
			if aclSize-offset < unsafe.Sizeof(windows.ACE_HEADER{}) {
				return nil, nil, false, errors.New("truncated ACL entry")
			}
			var ace *windows.ACCESS_ALLOWED_ACE
			if err := windows.GetAce(existingDACL, i, &ace); err != nil {
				return nil, nil, false, err
			}
			if ace == nil || uintptr(unsafe.Pointer(ace)) != aclBase+offset {
				return nil, nil, false, errors.New("malformed ACE pointer")
			}
			aceSize := uintptr(ace.Header.AceSize)
			if aceSize < unsafe.Sizeof(windows.ACE_HEADER{}) || aceSize%4 != 0 || aceSize > aclSize-offset {
				return nil, nil, false, errors.New("invalid ACE size")
			}
			offset += aceSize
			if ace.Header.AceFlags&windows.INHERITED_ACE != 0 {
				hasInherited = true
				continue
			}
			if isExplicitDenyACE(ace.Header.AceType) {
				if seenExplicitNonDeny {
					return nil, nil, false, errors.New("noncanonical explicit DACL")
				}
				retainedACEs = append(retainedACEs, ace)
				continue
			}
			seenExplicitNonDeny = true
			if ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE {
				aceSID, err := validateAllowACESID(ace, aceSize)
				if err != nil {
					return nil, nil, false, err
				}
				if aceSID.Equals(owner.sid) {
					ownerGrants++
					if ace.Mask == fileAllAccess && ace.Header.AceFlags == ownerInheritFlags {
						exactOwnerGrant = true
					}
					continue
				}
			}
			retainedACEs = append(retainedACEs, ace)
		}
		if !defaulted && control&windows.SE_DACL_PROTECTED != 0 && !hasInherited && ownerGrants == 1 && exactOwnerGrant {
			return nil, nil, true, nil
		}
	}

	if len(retainedACEs) == 0 {
		return nil, owner.dirACL, false, nil
	}

	rev := uint32(aclRevision)
	total := uint32(unsafe.Sizeof(windows.ACL{})) + uint32(owner.dirACE.Header.AceSize)
	for _, ace := range retainedACEs {
		if ace.Header.AceType >= 5 {
			rev = aclRevisionDS
		}
		if uint32(ace.Header.AceSize) > maxACLSize-total {
			return nil, nil, false, errors.New("explicit ACL exceeds Windows size limit")
		}
		total += uint32(ace.Header.AceSize)
	}

	buf := make([]uint32, (total+3)/4)
	acl := (*windows.ACL)(unsafe.Pointer(&buf[0]))
	aclBytes := uint32(len(buf) * 4)
	if r1, _, e1 := procInitializeAcl.Call(uintptr(unsafe.Pointer(acl)), uintptr(aclBytes), uintptr(rev)); r1 == 0 {
		return nil, nil, false, e1
	}
	for _, ace := range retainedACEs {
		if r1, _, e1 := procAddAce.Call(
			uintptr(unsafe.Pointer(acl)),
			uintptr(rev),
			maxACEPosition,
			uintptr(unsafe.Pointer(ace)),
			uintptr(ace.Header.AceSize),
		); r1 == 0 {
			return nil, nil, false, e1
		}
	}
	if r1, _, e1 := procAddAce.Call(
		uintptr(unsafe.Pointer(acl)),
		uintptr(rev),
		maxACEPosition,
		uintptr(unsafe.Pointer(owner.dirACE)),
		uintptr(owner.dirACE.Header.AceSize),
	); r1 == 0 {
		return nil, nil, false, e1
	}
	if !isValidACL(acl) {
		return nil, nil, false, errors.New("constructed invalid DACL")
	}
	return buf, acl, false, nil
}

func isTransientACLError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_BUSY:
		return true
	default:
		return false
	}
}

// Why: Go's MkdirAll ignores Unix mode bits on Windows; apply a protected owner-grant DACL directly on a verified directory handle instead of shelling out to whoami/icacls, which HIPS/AV or stripped PATH can block.
func PrivateDir(path string) error {
	if isVolumeRootPath(path) {
		return errors.New("Cannot protect the private directory: cannot protect a volume root")
	}
	if err := os.MkdirAll(path, 0o700); err != nil {
		return err
	}
	owner, err := currentOwnerAccess()
	if err != nil {
		return err
	}
	handle, err := openDirectoryForACL(path)
	if err != nil {
		return fmt.Errorf("Cannot protect the private directory: %w", err)
	}
	defer windows.CloseHandle(handle)
	const info = windows.DACL_SECURITY_INFORMATION | windows.PROTECTED_DACL_SECURITY_INFORMATION
	for attempt := 0; ; attempt++ {
		backing, dacl, alreadyProtected, err := buildProtectedDACL(handle, owner)
		if err == nil {
			if alreadyProtected {
				return nil
			}
			err = windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT, info, nil, nil, dacl, nil)
			runtime.KeepAlive(backing)
			if err == nil {
				return nil
			}
		}
		if !isTransientACLError(err) || attempt >= len(replaceRetryDelays) {
			return fmt.Errorf("Cannot protect the private directory: %w", err)
		}
		time.Sleep(replaceRetryDelays[attempt])
	}
}

// Why: Create an exclusive owner-protected file in an externally owned directory without mutating the parent directory or sibling ACLs.
func CreatePrivateFile(path string) (*os.File, error) {
	owner, err := currentOwnerAccess()
	if err != nil {
		return nil, err
	}
	ptr, err := windows.UTF16PtrFromString(extendedWinPath(path))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var pinner runtime.Pinner
	pinner.Pin(owner.fileSD)
	defer pinner.Unpin()
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: owner.fileSD,
	}
	handle, err := windows.CreateFile(
		ptr,
		windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		&sa,
		windows.CREATE_NEW,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if err := requirePersistentACLs(handle); err != nil {
		_ = windows.CloseHandle(handle)
		_ = os.Remove(path)
		return nil, fmt.Errorf("Cannot protect the private file: %w", err)
	}
	return os.NewFile(uintptr(handle), path), nil
}

var replaceRetryDelays = []time.Duration{
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
	160 * time.Millisecond,
	320 * time.Millisecond,
}

func IsTransientReplaceError(err error) bool {
	if err == nil {
		return false
	}
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	switch errno {
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_ACCESS_DENIED, windows.ERROR_LOCK_VIOLATION, windows.ERROR_BUSY:
		return true
	default:
		return false
	}
}

func ClassifyReplaceError(err error) string {
	if err == nil {
		return ""
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case windows.ERROR_SHARING_VIOLATION:
			return "windows-sharing-violation"
		case windows.ERROR_LOCK_VIOLATION:
			return "windows-lock-violation"
		case windows.ERROR_ACCESS_DENIED:
			return "windows-access-denied"
		case windows.ERROR_BUSY:
			return "windows-busy"
		}
	}
	if errors.Is(err, os.ErrPermission) {
		return "permission-denied"
	}
	return "io-error"
}

func ReplaceFile(from, to string) error {
	source, err := windows.UTF16PtrFromString(extendedWinPath(from))
	if err != nil {
		return err
	}
	target, err := windows.UTF16PtrFromString(extendedWinPath(to))
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err = windows.MoveFileEx(source, target, windows.MOVEFILE_REPLACE_EXISTING)
		if err == nil || !IsTransientReplaceError(err) || attempt >= len(replaceRetryDelays) {
			return err
		}
		time.Sleep(replaceRetryDelays[attempt])
	}
}

func TryLock(file *os.File) (bool, error) { return TryFileLock(file, false) }

func TryFileLock(file *os.File, shared bool) (bool, error) {
	mode := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if !shared {
		mode |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(file.Fd()), mode, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return false, nil
	}
	return err == nil, err
}

func Lock(file *os.File, shared bool) error {
	var mode uint32
	if !shared {
		mode = windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	return windows.LockFileEx(windows.Handle(file.Fd()), mode, 0, 1, 0, &windows.Overlapped{})
}
