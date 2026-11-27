package main

import (
	"github.com/RongStudy/forgeGo/examples/internal/demo"
	"github.com/RongStudy/forgeGo/examples/internal/web"
	"github.com/RongStudy/forgeGo/forge/modules/gorm/mysql"
)

func main() { demo.Main(web.Module(), mysql.New()) }
