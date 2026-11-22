package main

import (
	"embed"
	"encoding/json"
	"io/fs"
	"log"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
)

//go:embed all:frontend
var assets embed.FS

func main() {
	files, err := fs.Sub(assets, "frontend")
	if err != nil {
		log.Fatal(err)
	}
	service := &App{}
	app := application.New(application.Options{
		Name:         "替明 · Excel 测试数据生成器",
		Description:  "为开发交付生成保留结构与关联的虚构 Excel 数据",
		Services:     []application.Service{application.NewService(service)},
		Assets:       application.AssetOptions{Handler: application.AssetFileServerFS(files)},
		MarshalError: func(err error) []byte { b, _ := json.Marshal(map[string]string{"message": err.Error()}); return b },
	})
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title: "替明 · Excel 测试数据生成器",
		Width: 1280, Height: 860, MinWidth: 980, MinHeight: 680,
		URL: "/",
	})
	if err = app.Run(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
