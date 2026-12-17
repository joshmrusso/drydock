package main

// Register the junit and regex check parsers (spec C1).
import (
	_ "github.com/joshmrusso/drydock/internal/check/parse/junit"
	_ "github.com/joshmrusso/drydock/internal/check/parse/regex"
)
