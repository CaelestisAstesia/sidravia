package winservice

import (
	"errors"

	"golang.org/x/sys/windows"
)

// CheckServiceIdentity verifies the service context before opening private
// data. Listen independently checks again when it takes ownership of the pipe.
func CheckServiceIdentity() error {
	_, _, err := verifiedServiceIdentity()
	return err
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
	groups, err := token.GetTokenGroups()
	if err != nil {
		return nil, "", err
	}
	for _, group := range groups.AllGroups() {
		if group.Attributes&windows.SE_GROUP_ENABLED != 0 && group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return nil, "", ErrAccessDenied
		}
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
