package main

import (
	"github.com/RongStudy/forgeGo/examples/internal/demo"
	"github.com/RongStudy/forgeGo/examples/internal/web"
	"github.com/RongStudy/forgeGo/forge/modules/gorm"
)

func main() { demo.Main(web.Module(), gorm.New()) }
