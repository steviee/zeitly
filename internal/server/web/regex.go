package web

import "regexp"

func validRegex(s string) error {
	_, err := regexp.Compile(s)
	return err
}
