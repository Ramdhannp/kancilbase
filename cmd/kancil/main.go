// Command kancil menjalankan KancilBase: server, mode dev, migrasi, dan manajemen superuser.
package main

import (
	"os"

	"github.com/Ramdhannp/kancilbase/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
