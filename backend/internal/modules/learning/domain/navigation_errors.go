package domain

import "errors"

var (
	errNoNextQuestion     = errors.New("learning: no next question")
	errNoPreviousQuestion = errors.New("learning: no previous question")
)
