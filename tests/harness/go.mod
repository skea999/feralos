module feralos/tests/harness

go 1.22.2

require (
	feralos/src v0.0.0
	gopkg.in/yaml.v3 v3.0.1
)

require (
	golang.org/x/sys v0.20.0 // indirect
	golang.org/x/term v0.15.0 // indirect
)

replace feralos/src => ../../src
