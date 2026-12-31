//go:build !dev

package main

import "os"

func run(c *core) { c.serve(os.Stdin, os.Stdout) }
