//go:build !windows

package main

import "errors"

func currentOperatorTarget(string) (operatorTarget, string) { return operatorTarget{}, "unsupported" }
func applyOperator(operatorTarget) error                    { return errors.ErrUnsupported }
func requestInteractiveOperator(string, string) int         { return 1 }
