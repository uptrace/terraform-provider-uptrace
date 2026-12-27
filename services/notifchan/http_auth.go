package notifchan

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/uptrace/terraform/api"
	"github.com/uptrace/terraform/tfutil"
)

var httpAuthMethods = []string{
	string(api.HTTPAuthMethodNone),
	string(api.HTTPAuthMethodBasicAuth),
	string(api.HTTPAuthMethodBearer),
}

// httpAuthFields points at the attributes that say how a channel authenticates
// against its URL. The webhook and the Alertmanager channel have the same four.
type httpAuthFields struct {
	AuthMethod *types.String
	Username   *types.String
	Password   *types.String
	Token      *types.String
}

// addHTTPAuthAttributes adds the four attributes to a channel's schema. None is
// computed. omitted is the sentence that says what a configuration without
// auth_method means for the channel, or empty.
func addHTTPAuthAttributes(attrs map[string]schema.Attribute, omitted string) {
	method := "Authentication method: none, basic_auth, or bearer."
	if omitted != "" {
		method += " " + omitted
	}
	attrs["auth_method"] = schema.StringAttribute{
		Optional:    true,
		Description: method,
		Validators: []validator.String{
			stringvalidator.OneOf(httpAuthMethods...),
		},
	}
	attrs["username"] = schema.StringAttribute{
		Optional:    true,
		Description: "Username for basic_auth.",
	}
	attrs["password"] = schema.StringAttribute{
		Optional:    true,
		Sensitive:   true,
		Description: "Password for basic_auth.",
	}
	attrs["token"] = schema.StringAttribute{
		Optional:    true,
		Sensitive:   true,
		Description: "Token for bearer auth.",
	}
}

// validateHTTPAuth holds the credentials to the ones auth_method takes.
func validateHTTPAuth(f httpAuthFields, diags *diag.Diagnostics) {
	if f.AuthMethod.IsUnknown() {
		return
	}
	if f.AuthMethod.IsNull() {
		if fieldIsSet(*f.Username) || fieldIsSet(*f.Password) || fieldIsSet(*f.Token) {
			diags.AddAttributeError(
				path.Root("auth_method"),
				"auth_method is required",
				"auth_method must be set when username, password, or token is set.",
			)
		}
		return
	}

	switch f.AuthMethod.ValueString() {
	case "basic_auth":
		requireField(*f.Username, path.Root("username"), `auth_method is "basic_auth"`, diags)
		requireField(*f.Password, path.Root("password"), `auth_method is "basic_auth"`, diags)
		forbidField(*f.Token, path.Root("token"), `auth_method is "basic_auth"`, diags)
	case "bearer":
		requireField(*f.Token, path.Root("token"), `auth_method is "bearer"`, diags)
		forbidField(*f.Username, path.Root("username"), `auth_method is "bearer"`, diags)
		forbidField(*f.Password, path.Root("password"), `auth_method is "bearer"`, diags)
	case "none":
		forbidField(*f.Username, path.Root("username"), `auth_method is "none"`, diags)
		forbidField(*f.Password, path.Root("password"), `auth_method is "none"`, diags)
		forbidField(*f.Token, path.Root("token"), `auth_method is "none"`, diags)
	}
}

// buildHTTPAuth converts the attributes. A null auth_method is sent as no key,
// which the server stores as none.
func buildHTTPAuth(f httpAuthFields) api.HTTPAuth {
	//exhaustruct:enforce
	return api.HTTPAuth{
		AuthMethod: api.HTTPAuthMethod(f.AuthMethod.ValueString()),
		Username:   f.Username.ValueString(),
		Password:   f.Password.ValueString(),
		Token:      f.Token.ValueString(),
	}
}

// applyHTTPAuth writes the served authentication into the attributes. The
// server masks the password and the token, so the state keeps the ones it has.
//
// The server answers none for a channel with no auth_method. A null stays null
// then: Terraform fails an apply whose result differs from the plan.
func applyHTTPAuth(a api.HTTPAuth, f httpAuthFields) {
	if a.AuthMethod != api.HTTPAuthMethodNone || !f.AuthMethod.IsNull() {
		*f.AuthMethod = tfutil.EnumToValue(&a.AuthMethod)
	}
	*f.Username = tfutil.StringFromPtr(&a.Username)
	*f.Password = tfutil.PreserveIfEmpty(a.Password, *f.Password)
	*f.Token = tfutil.PreserveIfEmpty(a.Token, *f.Token)
}
