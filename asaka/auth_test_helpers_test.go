package asaka_test

import "strconv"

func (u RsUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u RsUser) AuthPassword() string      { return "" }
func (u RsUser) AuthRememberToken() string { return "" }

func (u BkUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u BkUser) AuthPassword() string      { return "" }
func (u BkUser) AuthRememberToken() string { return "" }

func (u FpUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u FpUser) AuthPassword() string      { return "" }
func (u FpUser) AuthRememberToken() string { return "" }

func (u MpUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u MpUser) AuthPassword() string      { return "" }
func (u MpUser) AuthRememberToken() string { return "" }

func (u QcUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u QcUser) AuthPassword() string      { return "" }
func (u QcUser) AuthRememberToken() string { return "" }

func (u spUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u spUser) AuthPassword() string      { return "" }
func (u spUser) AuthRememberToken() string { return "" }

func (u WpUser) AuthIdentifier() string    { return strconv.FormatInt(u.ID, 10) }
func (u WpUser) AuthPassword() string      { return "" }
func (u WpUser) AuthRememberToken() string { return "" }
