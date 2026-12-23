# Terraform Provider Development

Rules here apply to `terraform/`, the Terraform provider. It is a separate Go module, and
the app CI copies it to the public GitHub repository that the Terraform Registry reads.
`README.md` is the user guide, `CONTRIBUTING.md` holds the commands, and
`docs/architecture/terraform.md` of the app repository says why the module is shaped this way.

## What differs from the root AGENTS.md

- **Import no package of `github.com/uptrace/uptrace`.** The public mirror builds without the
  app, so such an import does not build there (ADR-0464). Copy a small helper instead.
- **The root rules that name an app package do not apply.** The module cannot import
  `pkg/json`, `pkg/validerr`, `pkg/httperr`, `pkg/httpkit`, `pkg/pg` or `pkg/fx`. Use
  `encoding/json`, the diagnostics and validators of the plugin framework, and the generated
  client in `api/`. The rules on `pkg/api`, `api_out.go`, migrations, build tags and
  `featflag` are about the app and do not apply either.
- **Do not edit `api/` or `docs/`.** `api/` is written by `task generate:api` at the app root,
  from `openapi/` of the same commit and the operations of `cmd/apigen/terraform.yaml`
  (ADR-0465). Run `task docs` after a change to a schema description or to `examples/`.
  Commit the result. CI fails when either one is stale.
- **Tests follow `CONTRIBUTING.md` § Writing tests**, not `docs/go-test-conventions.md`: a unit
  test sits in a `*_unit_test.go` file of the package; an acceptance test sits in a
  `*_acc_test.go` file of the external test package, starts with `TestAcc`, and holds
  `PreCheck`, `CheckDestroy` and an import step. The acceptance tests run only with
  `TF_ACC=1`.
- **A resource type name, an attribute name and an import ID format are frozen**
  (`terraform:TC-2`). A rename ships a state upgrade and a major version: before v1.0.0, the
  next minor, as `RELEASING.md` states.
- **Run the checks from this directory**: `task test`, `task vet`, `task lint`,
  `task fmt:check`. No lane of the root `task test` reaches this module. Before a pull request
  that changes only `terraform/`, run these and the root package tests,
  `go test -short -count=1 .` at the app root, in place of the root `task test`: the root
  package tests check the architecture citations of the files here.
- **Release with a tag `terraform/vX.Y.Z` on a commit of `main`**, as `RELEASING.md` states.
  Never push to the GitHub mirror by hand.
