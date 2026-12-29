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

// httpAuthModel holds the attributes that say how a channel authenticates
// against its URL. The webhook and the Alertmanager channel have the same four,
// and their models embed it.
type httpAuthModel struct {
	AuthMethod types.String `tfsdk:"auth_method"`
	Username   types.String `tfsdk:"username"`
	Password   types.String `tfsdk:"password"`
	Token      types.String `tfsdk:"token"`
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
func (m *httpAuthModel) validateHTTPAuth(diags *diag.Diagnostics) {
	if m.AuthMethod.IsUnknown() {
		return
	}
	if m.AuthMethod.IsNull() {
		if fieldIsSet(m.Username) || fieldIsSet(m.Password) || fieldIsSet(m.Token) {
			diags.AddAttributeError(
				path.Root("auth_method"),
				"auth_method is required",
				"auth_method must be set when username, password, or token is set.",
			)
		}
		return
	}

	switch m.AuthMethod.ValueString() {
	case "basic_auth":
		requireField(m.Username, path.Root("username"), `auth_method is "basic_auth"`, diags)
		requireField(m.Password, path.Root("password"), `auth_method is "basic_auth"`, diags)
		forbidField(m.Token, path.Root("token"), `auth_method is "basic_auth"`, diags)
	case "bearer":
		requireField(m.Token, path.Root("token"), `auth_method is "bearer"`, diags)
		forbidField(m.Username, path.Root("username"), `auth_method is "bearer"`, diags)
		forbidField(m.Password, path.Root("password"), `auth_method is "bearer"`, diags)
	case "none":
		forbidField(m.Username, path.Root("username"), `auth_method is "none"`, diags)
		forbidField(m.Password, path.Root("password"), `auth_method is "none"`, diags)
		forbidField(m.Token, path.Root("token"), `auth_method is "none"`, diags)
	}
}

// httpAuth converts the attributes. A null auth_method is sent as no key,
// which the server stores as none.
func (m *httpAuthModel) httpAuth() api.HTTPAuth {
	//exhaustruct:enforce
	return api.HTTPAuth{
		AuthMethod: api.HTTPAuthMethod(m.AuthMethod.ValueString()),
		Username:   m.Username.ValueString(),
		Password:   m.Password.ValueString(),
		Token:      m.Token.ValueString(),
	}
}

// applyHTTPAuth writes the served authentication into the attributes. The
// server masks the password and the token, so the state keeps the ones it has.
//
// The server answers none for a channel with no auth_method. A null stays null
// then: Terraform fails an apply whose result differs from the plan.
func (m *httpAuthModel) applyHTTPAuth(a api.HTTPAuth) {
	if a.AuthMethod != api.HTTPAuthMethodNone || !m.AuthMethod.IsNull() {
		m.AuthMethod = tfutil.EnumToValue(&a.AuthMethod)
	}
	m.Username = tfutil.StringFromPtr(&a.Username)
	m.Password = tfutil.PreserveIfEmpty(a.Password, m.Password)
	m.Token = tfutil.PreserveIfEmpty(a.Token, m.Token)
}
