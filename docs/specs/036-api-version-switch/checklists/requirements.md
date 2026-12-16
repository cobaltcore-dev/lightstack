# Specification Quality Checklist: `api_version` — select the actual or previous OpenStack release

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-14
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- The product is an API server, so its user-facing surface is configuration keys, HTTP headers and
  status codes; naming them (`api_version`, `OpenStack-API-Version`, `406`, chart value `apiVersion`)
  is the interface, not implementation. No language, package or file layout is prescribed.
- FR-011 resolved 2026-12-14 (Clarifications): Block Storage advertises one maximum, `3.71`, in both
