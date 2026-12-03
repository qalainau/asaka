package main

import (
	laravel "go.laravel.com"

	"github.com/qalainau/asaka/bootstrap"
)

func main() {
	laravel.Run(bootstrap.Options())
}
