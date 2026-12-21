package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/capability"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
)

const (
	codePostTypeRuntimeDisabled  = "post_type_runtime_disabled"
	codePostTypeNotFound         = "post_type_not_found"
	codePostTypeReadOnly         = "post_type_read_only"
	codePostTypeExists           = "post_type_exists"
	codePostTypeReserved         = "post_type_reserved"
	codePostTypeHasContent       = "post_type_has_content"
	codePostTypeReferenced       = "post_type_referenced"
	codePostTypeChanged          = "post_type_changed"
	codePostTypeCountUnavailable = "post_type_count_unavailable"
	codePostTypeInvalid          = "post_type_invalid"
	codeInternalError            = "internal_error"
	codeInsufficientPermissions  = "INSUFFICIENT_PERMISSIONS"
	msgInsufficientPermissions   = "You do not have permission to access this resource"
)

func primaryRole(principal kernel.Principal) string {
	if len(principal.Roles) == 0 {
		return ""
	}
	return principal.Roles[0]
}

func writeLegacy(w http.ResponseWriter, data any, withMeta bool) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	envelope := legacyEnvelope{Data: data}
	if withMeta {
		envelope.Meta = map[string]string{
			"timestamp": time.Now().Format(time.RFC3339),
		}
	}
	_ = json.NewEncoder(w).Encode(envelope)
}

// legacyEnvelope reproduces the exact pre-module response bytes for the
// post-type endpoints: data plus an explicit error:null plus a timestamp
// meta. encoding/json cannot emit a null for an omitempty field, so this
// dedicated struct (no omitempty on Error) preserves the legacy shape.
// New endpoints should use httpx.Success instead; these keep the legacy
// shape so clients observe zero drift across the extraction.
type legacyEnvelope struct {
	Data  any               `json:"data"`
	Error any               `json:"error"`
	Meta  map[string]string `json:"meta,omitempty"`
}

// postTypeRequest is the strict-decoded write shape for the runtime
// post type endpoints. It deliberately has no source field: the source
// is assigned by the registry (always runtime for these endpoints), so a
// caller sending one is refused as an unknown field.
type postTypeRequest struct {
	Name          string                    `json:"name"`
	Slug          string                    `json:"slug"`
	Description   string                    `json:"description"`
	NameID        string                    `json:"name_id"`
	DescriptionID string                    `json:"description_id"`
	Supports      []string                  `json:"supports"`
	Fields        []customfield.FieldSchema `json:"fields"`
	SystemFields  []customfield.FieldSchema `json:"systemFields"`
	Hidden        bool                      `json:"hidden"`
}

func (req postTypeRequest) toPostType() posttype.PostType {
	return posttype.PostType{
		Name:          req.Name,
		Slug:          req.Slug,
		Description:   req.Description,
		NameID:        req.NameID,
		DescriptionID: req.DescriptionID,
		Supports:      req.Supports,
		Fields:        req.Fields,
		SystemFields:  req.SystemFields,
		Hidden:        req.Hidden,
	}
}

// decodePostTypeRequest strict-decodes one write body (unknown fields
// refused, no trailing data) and writes the 422 itself on failure.
func decodePostTypeRequest(w http.ResponseWriter, r *http.Request) (posttype.PostType, bool) {
	body := r.Body
	if body == nil {
		body = http.NoBody
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	var req postTypeRequest
	if err := decoder.Decode(&req); err != nil {
		httpx.Error(w, http.StatusUnprocessableEntity, codePostTypeInvalid, "Invalid post type: "+err.Error(), nil)
		return posttype.PostType{}, false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		httpx.Error(w, http.StatusUnprocessableEntity, codePostTypeInvalid, "Invalid post type: trailing data", nil)
		return posttype.PostType{}, false
	}
	return req.toPostType(), true
}

// validationFields lists every wrong field of one definition so callers
// can say what to fix. It mirrors the domain Validate checks aspect by
// aspect; an empty map means the failure was a runtime cap, not a field.
func validationFields(pt posttype.PostType) map[string]string {
	fields := map[string]string{}
	if err := posttype.ValidateName(pt.Name); err != nil {
		fields["name"] = err.Error()
	}
	if err := posttype.ValidateSlug(pt.Slug); err != nil {
		fields["slug"] = err.Error()
	}
	if err := posttype.ValidateDescription(pt.Description); err != nil {
		fields["description"] = err.Error()
	}
	if err := posttype.ValidateSupports(pt.Supports); err != nil {
		fields["supports"] = err.Error()
	}
	if err := posttype.ValidateNameID(pt.NameID); err != nil {
		fields["name_id"] = err.Error()
	}
	if err := posttype.ValidateDescriptionID(pt.DescriptionID); err != nil {
		fields["description_id"] = err.Error()
	}
	if err := posttype.ValidateFieldCount(pt.Fields, pt.SystemFields); err != nil {
		fields["fields"] = err.Error()
	}
	if err := customfield.ValidateFields(pt.Fields); err != nil {
		fields["fields"] = err.Error()
	}
	if err := customfield.ValidateFields(pt.SystemFields); err != nil {
		fields["systemFields"] = err.Error()
	}
	return fields
}

// isPostTypeValidationError reports whether err is one of the domain or
// custom-field validation sentinels (the 422 family).
func isPostTypeValidationError(err error) bool {
	for _, sentinel := range []error{
		posttype.ErrInvalidPostTypeName,
		posttype.ErrInvalidPostTypeDescription,
		posttype.ErrInvalidPostTypeSlug,
		posttype.ErrInvalidSupports,
		posttype.ErrInvalidPostTypeNameID,
		posttype.ErrInvalidPostTypeDescriptionID,
		posttype.ErrTooManyPostTypeFields,
		posttype.ErrTooManyRuntimePostTypeFields,
		posttype.ErrTooManyPostTypes,
		customfield.ErrFieldNameRequired,
		customfield.ErrFieldSlugInvalid,
		customfield.ErrFieldTypeInvalid,
		customfield.ErrSelectRequiresOpts,
		customfield.ErrSelectEmptyOption,
		customfield.ErrNumberMinGTMax,
		customfield.ErrNumberRangeInvalidType,
		customfield.ErrMaxLengthInvalid,
		customfield.ErrMaxItemsInvalid,
		customfield.ErrDuplicateFieldSlug,
	} {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// roleDTO is the JSON shape of a registered role for the roles endpoint.
type roleDTO struct {
	Name      string   `json:"name"`
	PostTypes []string `json:"postTypes,omitempty"`
	AllTypes  bool     `json:"allTypes"`
	Publish   bool     `json:"publish"`
	Media     bool     `json:"media"`
	Comments  bool     `json:"comments"`
	IsAdmin   bool     `json:"isAdmin"`
}

// PostTypeServiceInterface defines the interface for post type service
type PostTypeServiceInterface interface {
	GetAll() []posttype.PostType
	GetBySlug(slug string) (posttype.PostType, error)
	Register(pt posttype.PostType) error
	Create(pt posttype.PostType) (posttype.PostType, error)
	Update(slug string, pt posttype.PostType) (posttype.PostType, error)
	Delete(slug string) error
	GetUserFields() []customfield.FieldSchema
	GetUserSystemFields() []customfield.FieldSchema
}

// Role is the assignable-role shape the roles endpoint serializes. It
// mirrors the users module's role record; core adapts *role.Service to the
// RoleCapabilities interface below until the users module lands.
type Role struct {
	Name      string
	PostTypes []string
	AllTypes  bool
	Publish   bool
	Media     bool
	Comments  bool
	IsAdmin   bool
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	IsAdmin(name string) bool
	ManageablePostTypes(name string, allSlugs []string) []string
	CanPublish(name string) bool
	CanMedia(name string) bool
	CanComment(name string) bool
	GetAll() []Role
}

// Handler handles post type HTTP requests.
type Handler struct {
	postTypeService     PostTypeServiceInterface
	commentsEnabled     bool
	registrationEnabled *bool
	resolve             kernel.CapabilityResolver
	roles               RoleCapabilities
}

// commentatorAllowed reports whether the Commentator role may be assigned:
// it requires the comment system and self-registration both enabled. An
// unset registration override defaults to the comments flag, preserving
// the legacy coupling shared with the users module.
func (h *Handler) commentatorAllowed() bool {
	if h.registrationEnabled != nil {
		return h.commentsEnabled && *h.registrationEnabled
	}
	return h.commentsEnabled
}

// listPostTypes returns the registered post types. Hidden is a presentation
// flag: the registry (and content validation, templates, importers) still
// resolves hidden types; only external consumers of the list skip them. The
// admin endpoint includes hidden types (with their hidden flag) so the admin
// panel can decide what to surface; the public endpoint excludes them.
// The "comment" sentinel is meaningless without the comment system, so it is
// dropped from the list when comments are disabled.
func (h *Handler) listPostTypes(includeHidden bool) []posttype.PostType {
	all := h.postTypeService.GetAll()
	result := make([]posttype.PostType, 0, len(all))
	for _, pt := range all {
		if !includeHidden && pt.Hidden {
			continue
		}
		if !h.commentsEnabled && pt.Slug == "comment" {
			continue
		}
		result = append(result, pt)
	}
	return result
}

// roleScopedPostTypes narrows postTypes to the ones the caller may manage.
// Without a resolver — or for the admin grant — the list is returned as-is.
// Otherwise each type is checked individually, which is equivalent to the
// legacy batch ManageablePostTypes lookup.
func (h *Handler) roleScopedPostTypes(principal kernel.Principal, postTypes []posttype.PostType) []posttype.PostType {
	if h.resolve == nil {
		return postTypes
	}
	if h.resolve(principal, string(capability.CapabilityAdmin)) {
		return postTypes
	}

	result := make([]posttype.PostType, 0, len(postTypes))
	for _, pt := range postTypes {
		if h.resolve(principal, capability.ManageContent(pt.Slug)) {
			result = append(result, pt)
		}
	}
	return result
}

// requireAdmin fails closed unless the caller is an administrator
// (capability resolver attached and granting admin). The write endpoints
// serve both realms through the dual-auth mount, and the resolver
// resolves API-key principals exactly like JWT ones — a non-admin key
// and a non-admin session both answer 403 here.
func (h *Handler) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok || h.resolve == nil || !h.resolve(principal, string(capability.CapabilityAdmin)) {
		httpx.Error(w, http.StatusForbidden, codeInsufficientPermissions, msgInsufficientPermissions, nil)
		return false
	}
	return true
}

// writePostTypeError maps one runtime-write domain error to its HTTP
// shape. Validation failures list every wrong field in details.fields.
func (h *Handler) writePostTypeError(w http.ResponseWriter, pt posttype.PostType, err error) {
	var hasContent *posttype.HasContentError
	var referenced *posttype.ReferencedError
	switch {
	case errors.Is(err, posttype.ErrPostTypeRuntimeDisabled):
		httpx.Error(w, http.StatusNotFound, codePostTypeRuntimeDisabled, err.Error(), nil)
	case errors.Is(err, posttype.ErrPostTypeNotFound):
		httpx.Error(w, http.StatusNotFound, codePostTypeNotFound, err.Error(), nil)
	case errors.Is(err, posttype.ErrPostTypeReadOnly):
		httpx.Error(w, http.StatusForbidden, codePostTypeReadOnly, err.Error(), nil)
	case errors.Is(err, posttype.ErrPostTypeExists):
		httpx.Error(w, http.StatusConflict, codePostTypeExists, err.Error(), nil)
	case errors.Is(err, posttype.ErrPostTypeReserved):
		httpx.Error(w, http.StatusUnprocessableEntity, codePostTypeReserved, err.Error(), nil)
	case errors.As(err, &referenced):
		httpx.Error(w, http.StatusConflict, codePostTypeReferenced, err.Error(), map[string]any{
			"slug":       referenced.Slug,
			"references": referenced.References,
		})
	case errors.Is(err, posttype.ErrPostTypeChanged):
		httpx.Error(w, http.StatusConflict, codePostTypeChanged, err.Error(), nil)
	case errors.Is(err, posttype.ErrPostTypeCountUnavailable):
		httpx.Error(w, http.StatusServiceUnavailable, codePostTypeCountUnavailable, "Could not count the content for this post type; try again", nil)
	case errors.As(err, &hasContent):
		details := map[string]any{
			"slug":  hasContent.Slug,
			"count": hasContent.Count,
		}
		if hasContent.Field != "" {
			details["field"] = hasContent.Field
		}
		httpx.Error(w, http.StatusConflict, codePostTypeHasContent, err.Error(), details)
	case isPostTypeValidationError(err):
		fields := validationFields(pt)
		if errors.Is(err, posttype.ErrInvalidPostTypeSlug) {
			if _, present := fields["slug"]; !present {
				fields["slug"] = "slug cannot change"
			}
		}
		httpx.Error(w, http.StatusUnprocessableEntity, codePostTypeInvalid, err.Error(), map[string]any{
			"fields": fields,
		})
	default:
		httpx.Error(w, http.StatusInternalServerError, codeInternalError, "Failed to change the post type", nil)
	}
}

// GetPostTypes returns all registered post types (including hidden ones, which
// carry their hidden flag so the admin UI can filter its surfaces). With a
// resolver attached, the list is scoped to the caller's manageable types: a
// config-restricted role (e.g. a journalist managing only "article") only sees
// the types it may actually use; admins always see everything.
func (h *Handler) GetPostTypes(w http.ResponseWriter, r *http.Request) {
	principal, _ := kernel.PrincipalFromContext(r.Context())
	postTypes := h.roleScopedPostTypes(principal, h.listPostTypes(true))

	writeLegacy(w, postTypes, true)
}

// GetRoles returns the registered roles (the assignable list the admin user
// management UI needs) plus the caller's own capabilities (what the content
// editor and navigation should surface). Requires roles; when the module was
// built without them it returns 404, mirroring the fail-closed stance of the
// config-driven role feature. Served here until the users module takes it over.
// The Commentator entry is filtered on the same predicate the users module
// gates admin creation with (comments and registration both enabled).
func (h *Handler) GetRoles(w http.ResponseWriter, r *http.Request) {
	if h.roles == nil {
		httpx.Error(w, http.StatusNotFound, "roles_unavailable", "Role registry is not configured", nil)
		return
	}

	principal, _ := kernel.PrincipalFromContext(r.Context())
	roleName := primaryRole(principal)

	all := h.postTypeService.GetAll()
	allSlugs := make([]string, 0, len(all))
	for _, pt := range all {
		allSlugs = append(allSlugs, pt.Slug)
	}

	allowCommentator := h.commentatorAllowed()
	roles := make([]roleDTO, 0, len(h.roles.GetAll()))
	for _, rl := range h.roles.GetAll() {
		if rl.Name == "Commentator" && !allowCommentator {
			continue
		}
		roles = append(roles, roleDTO(rl))
	}

	writeLegacy(w, map[string]any{
		"roles": roles,
		"me": map[string]any{
			"role":      roleName,
			"postTypes": h.roles.ManageablePostTypes(roleName, allSlugs),
			"publish":   h.roles.CanPublish(roleName),
			"media":     h.roles.CanMedia(roleName),
			"comments":  h.roles.CanComment(roleName),
			"isAdmin":   h.roles.IsAdmin(roleName),
		},
	}, true)
}

// GetPublicPostTypes returns visible post types without requiring
// authentication. Hidden types are excluded — public consumers must never see
// them.
func (h *Handler) GetPublicPostTypes(w http.ResponseWriter, r *http.Request) {
	postTypes := h.listPostTypes(false)

	writeLegacy(w, postTypes, true)
}

// GetUserFieldsEndpoint returns user field schemas (custom and system). It is
// admin-gated via the capability resolver, matching the core AdminOnly chain
// it replaces (403 INSUFFICIENT_PERMISSIONS with the identical message).
// Served here until the users module takes it over.
func (h *Handler) GetUserFieldsEndpoint(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok || h.resolve == nil || !h.resolve(principal, string(capability.CapabilityAdmin)) {
		httpx.Error(w, http.StatusForbidden, codeInsufficientPermissions, msgInsufficientPermissions, nil)
		return
	}

	writeLegacy(w, map[string]any{
		"fields":       h.postTypeService.GetUserFields(),
		"systemFields": h.postTypeService.GetUserSystemFields(),
	}, false)
}

// CreatePostType creates one runtime post type (admin only). It answers
// 201 with the stored definition, whose source is always runtime.
func (h *Handler) CreatePostType(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	pt, ok := decodePostTypeRequest(w, r)
	if !ok {
		return
	}
	created, err := h.postTypeService.Create(pt)
	if err != nil {
		h.writePostTypeError(w, pt, err)
		return
	}
	httpx.SendJSON(w, http.StatusCreated, httpx.Response{Data: created})
}

// UpdatePostType replaces one runtime post type's definition (admin
// only). The slug in the path wins; a body slug naming a different type
// is refused by the domain.
func (h *Handler) UpdatePostType(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	pt, ok := decodePostTypeRequest(w, r)
	if !ok {
		return
	}
	slug := chi.URLParam(r, "slug")
	if pt.Slug == "" {
		pt.Slug = slug
	}
	updated, err := h.postTypeService.Update(slug, pt)
	if err != nil {
		h.writePostTypeError(w, pt, err)
		return
	}
	httpx.Success(w, updated)
}

// DeletePostType removes one runtime post type (admin only). It is
// refused while content of the type exists.
func (h *Handler) DeletePostType(w http.ResponseWriter, r *http.Request) {
	if !h.requireAdmin(w, r) {
		return
	}
	if err := h.postTypeService.Delete(chi.URLParam(r, "slug")); err != nil {
		h.writePostTypeError(w, posttype.PostType{}, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// SetRegistrationEnabled adopts the registration gate consulted for the
// Commentator role in GetRoles. When unset it defaults to the comments
// flag, preserving the legacy coupling.
func (h *Handler) SetRegistrationEnabled(enabled bool) {
	h.registrationEnabled = &enabled
}

// New builds a Handler. A nil resolver disables role scoping (legacy
// allow-all); nil roles fail the roles endpoint closed with 404.
func New(
	postTypeService PostTypeServiceInterface,
	commentsEnabled bool,
	resolve kernel.CapabilityResolver,
	roles RoleCapabilities,
) *Handler {
	return &Handler{
		postTypeService: postTypeService,
		commentsEnabled: commentsEnabled,
		resolve:         resolve,
		roles:           roles,
	}
}
