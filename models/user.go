package models

import (
	"context"
	"time"

	"go.laravel.com/auth"
	"go.laravel.com/auth/social"
	"go.laravel.com/db"
	"go.laravel.com/mail"
)

// User is an account: a row of auth.users, read and written through the public.users view
// (database/migrations/sql/20261201000000_users_view.sql). Its ID is the UUID every profile, household and plan
// references. The display name, language and theme live in public.profiles, which a trigger creates on sign-up.
type User struct {
	ID              string           `json:"id" db:",uuid"`
	Email           string           `json:"email"`
	EmailVerifiedAt *time.Time       `json:"-"`
	Password        *string          `json:"-"`
	RememberToken   *string          `json:"-"`
	Provider        *social.Provider `json:"-"`
	ProviderID      *string          `json:"-"`
	// Google's name for a new account ({"full_name": ...}), which the sign-up trigger turns into the display name.
	RawUserMetaData db.JSON[map[string]any] `json:"-" db:"raw_user_meta_data,default"`
	CreatedAt       time.Time               `json:"-"`
	UpdatedAt       time.Time               `json:"-"`
}

var _ auth.Authenticatable = User{}

func (u User) AuthIdentifier() string {
	return u.ID
}

// AuthPassword is empty for an account made with Google, which signs in with Google only until it sets a password
// with a reset link.
func (u User) AuthPassword() string {
	if u.Password == nil {
		return ""
	}

	return *u.Password
}

func (u User) AuthRememberToken() string {
	if u.RememberToken == nil {
		return ""
	}

	return *u.RememberToken
}

// MailAddress is where password reset links go.
func (u User) MailAddress() mail.Address {
	return mail.Address{Email: u.Email}
}

func CurrentUser(ctx context.Context) *User {
	return auth.User[User](ctx)
}
