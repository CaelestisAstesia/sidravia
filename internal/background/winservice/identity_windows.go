package winservice

import (
	"errors"

	"golang.org/x/sys/windows"
)

// ServiceOperator returns the verified operator for private data selection.
// Listen checks the same identity again before publishing the pipe.
func ServiceOperator() (string, error) {
	_, operator, err := verifiedServiceIdentity()
	return operator, err
}

func verifiedServiceIdentity() (*windows.SID, string, error) {
	service, err := serviceIdentity()
	if err != nil {
		return nil, "", err
	}
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	if err != nil {
		return nil, "", err
	}
	var session uint32
	if err := windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &session); err != nil {
		return nil, "", err
	}
	if session != 0 || !windows.EqualSid(user.User.Sid, service) {
		return nil, "", ErrAccessDenied
	}
	// Virtual service logons may report elevation. Reject effective
	// administrator membership, regardless of the token's elevation flag.
	admin, err := enabledAdministrator(token)
	if err != nil || admin {
		return nil, "", errors.Join(ErrAccessDenied, err)
	}
	operator, err := readOperator(service)
	return service, operator, err
}

func checkOperator() (*windows.SID, error) {
	service, err := serviceIdentity()
	if err != nil {
		return nil, err
	}
	operator, err := readOperator(service)
	if err != nil {
		return nil, errors.Join(ErrAccessDenied, err)
	}
	user, err := windows.GetCurrentThreadEffectiveToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	if user.User.Sid.String() != operator {
		return nil, ErrAccessDenied
	}
	return service, nil
}
