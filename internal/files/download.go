package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// WriteRangeWithin writes data at offset in a regular file below root.
// Existing files must be regular, single-link files; a missing file is created
// exclusively. The root is pinned with the same no-follow checks used for
// uploads, and the path identity is checked again after opening. Callers must
// serialize writers for one partial file so a later rename cannot race a write.
func WriteRangeWithin(root, name string, offset int64, data []byte) (retErr error) {
	if offset < 0 {
		return errors.New("negative download offset")
	}
	rel, err := relativeName(name)
	if err != nil {
		return err
	}
	rootHandle, err := openRootSecure(root)
	if err != nil {
		return err
	}
	defer rootHandle.Close()

	before, statErr := rootHandle.Lstat(rel)
	exists := statErr == nil
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if exists && (before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() || hasMultipleLinks(before)) {
		return errUnsafePath
	}

	flags := os.O_WRONLY
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	file, err := rootHandle.OpenFile(rel, flags, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := file.Close(); retErr == nil {
			retErr = closeErr
		}
	}()

	opened, err := file.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || fileHasMultipleLinks(file, opened) || hasMultipleLinks(opened) || (exists && !os.SameFile(before, opened)) {
		return errUnsafePath
	}
	current, err := rootHandle.Lstat(rel)
	if err != nil {
		return err
	}
	if current.Mode()&os.ModeSymlink != 0 || !current.Mode().IsRegular() || fileHasMultipleLinks(file, current) || hasMultipleLinks(current) || !os.SameFile(opened, current) {
		return errUnsafePath
	}

	if offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return err
		}
	}
	for len(data) > 0 {
		n, writeErr := file.Write(data)
		if writeErr != nil {
			return writeErr
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}

	// A replacement between the write and this check must abort the transfer;
	// the caller will leave the row active/error instead of renaming it.
	openedAfter, err := file.Stat()
	if err != nil {
		return err
	}
	currentAfter, err := rootHandle.Lstat(rel)
	if err != nil {
		return err
	}
	if !os.SameFile(openedAfter, currentAfter) || currentAfter.Mode()&os.ModeSymlink != 0 || !currentAfter.Mode().IsRegular() || fileHasMultipleLinks(file, currentAfter) || hasMultipleLinks(currentAfter) {
		return errUnsafePath
	}
	return nil
}

// checkRenameSource pins the source descriptor before the link/unlink sequence.
// In particular, Windows FileInfo alone cannot reveal a hard link, so the
// descriptor query is part of the authorization check on every platform.
func checkRenameSource(root *os.Root, name string, expected os.FileInfo) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	info, statErr := file.Stat()
	current, currentErr := root.Lstat(name)
	unsafe := statErr != nil || currentErr != nil || !info.Mode().IsRegular() ||
		fileHasMultipleLinks(file, info) || hasMultipleLinks(info) ||
		!os.SameFile(expected, info) || !os.SameFile(info, current)
	closeErr := file.Close()
	if unsafe {
		return errUnsafePath
	}
	if statErr != nil {
		return statErr
	}
	if currentErr != nil {
		return currentErr
	}
	return closeErr
}

// RenameWithin publishes a regular, single-link file below root without ever
// replacing an existing destination. os.Root.Rename can overwrite, so the
// portable no-overwrite sequence is Link followed by Remove: Link creates the
// destination atomically and fails if it already exists, while Remove drops the
// old name only after the complete inode has been published. If the process is
// interrupted between those operations, a hidden partial name can be finished
// by a later call; an unrelated destination is never removed.
func RenameWithin(root, oldName, newName string) error {
	oldRel, err := relativeName(oldName)
	if err != nil {
		return err
	}
	newRel, err := relativeName(newName)
	if err != nil {
		return err
	}
	if oldRel == newRel {
		return errors.New("download source and destination are identical")
	}
	rootHandle, err := openRootSecure(root)
	if err != nil {
		return err
	}
	defer rootHandle.Close()

	oldInfo, err := rootHandle.Lstat(oldRel)
	if err != nil {
		return err
	}
	if oldInfo.Mode()&os.ModeSymlink != 0 || !oldInfo.Mode().IsRegular() {
		return errUnsafePath
	}
	newInfo, newErr := rootHandle.Lstat(newRel)
	if newErr == nil {
		// Link+Remove can be interrupted after Link. Finish only that exact
		// hidden-partial recovery case; an existing destination otherwise wins.
		if newInfo.Mode()&os.ModeSymlink == 0 && newInfo.Mode().IsRegular() &&
			os.SameFile(oldInfo, newInfo) && strings.HasPrefix(filepath.Base(oldRel), ".") &&
			strings.HasSuffix(oldRel, ".part") {
			if err := rootHandle.Remove(oldRel); err != nil {
				return err
			}
			return verifyRenameWithin(rootHandle, oldRel, newRel, oldInfo)
		}
		return errors.New("download destination already exists")
	} else if !os.IsNotExist(newErr) {
		return newErr
	}
	if hasMultipleLinks(oldInfo) {
		return errUnsafePath
	}
	if err := checkRenameSource(rootHandle, oldRel, oldInfo); err != nil {
		return err
	}

	if err := rootHandle.Link(oldRel, newRel); err != nil {
		return err
	}
	linkedNew, err := rootHandle.Lstat(newRel)
	if err != nil {
		return err
	}
	linkedOld, err := rootHandle.Lstat(oldRel)
	if err != nil {
		return err
	}
	if linkedNew.Mode()&os.ModeSymlink != 0 || !linkedNew.Mode().IsRegular() ||
		linkedOld.Mode()&os.ModeSymlink != 0 || !linkedOld.Mode().IsRegular() ||
		!os.SameFile(oldInfo, linkedNew) || !os.SameFile(linkedOld, linkedNew) {
		return errUnsafePath
	}
	if err := rootHandle.Remove(oldRel); err != nil {
		// Best-effort rollback restores the original single-name state when
		// possible. If rollback also fails, the next call can use the explicit
		// hidden-partial recovery path instead of overwriting either name.
		_ = rootHandle.Remove(newRel)
		return err
	}
	return verifyRenameWithin(rootHandle, oldRel, newRel, oldInfo)
}

// verifyRenameWithin checks the post-publication names and inode identity.
// The caller has already removed oldRel; a missing old name is required so a
// replacement cannot make the operation look successful.
func verifyRenameWithin(root *os.Root, oldRel, newRel string, expected os.FileInfo) error {
	newInfo, err := root.Lstat(newRel)
	if err != nil {
		return err
	}
	if _, err := root.Lstat(oldRel); err == nil {
		return errors.New("download source still exists after publication")
	} else if !os.IsNotExist(err) {
		return err
	}
	if newInfo.Mode()&os.ModeSymlink != 0 || !newInfo.Mode().IsRegular() ||
		hasMultipleLinks(newInfo) || !os.SameFile(expected, newInfo) {
		return errUnsafePath
	}
	file, err := root.Open(newRel)
	if err != nil {
		return err
	}
	opened, statErr := file.Stat()
	unsafe := statErr != nil || fileHasMultipleLinks(file, opened) || hasMultipleLinks(opened) ||
		!os.SameFile(expected, opened) || !os.SameFile(newInfo, opened)
	closeErr := file.Close()
	if unsafe {
		return errUnsafePath
	}
	if statErr != nil {
		return statErr
	}
	return closeErr
}
