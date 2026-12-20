package main

import (
	"path/filepath"

	"github.com/egoist/mygo"
)

type fileFilter = mygo.FileFilter

// system is what the view asks of the desktop: file dialogs and the file
// manager. Its methods block, and run off the main thread.
type system interface {
	OpenFile(title string, filter fileFilter) (string, error)
	SaveFile(title, name string, filter fileFilter) (string, error)
	Reveal(path string) error
}

// desktop is the system of a window, whose dialogs it owns.
type desktop struct{ win *mygo.Window }

func (d *desktop) OpenFile(title string, filter fileFilter) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: d.win, Title: title, Filters: []fileFilter{filter}})
	if err != nil || len(paths) == 0 {
		return "", err
	}
	return paths[0], nil
}

func (d *desktop) SaveFile(title, name string, filter fileFilter) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Parent: d.win, Title: title, DefaultPath: name, Filters: []fileFilter{filter}})
}

func (d *desktop) Reveal(path string) error { return mygo.Shell.RevealItem(path) }

func pathExt(path string) string { return filepath.Ext(path) }
