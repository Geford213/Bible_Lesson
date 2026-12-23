# Frontend architecture: Feature-Sliced Design

This repository uses a deliberately compact FSD layout. Create a folder only when a real slice or shared segment is introduced; do not add empty folders or split a small responsibility into artificial modules.

## Layers and dependency direction

Allowed dependency direction: `app -> pages -> widgets -> features -> entities -> shared`. A layer may depend on lower layers to its right, but never on a higher layer to its left. `shared` has no business-domain dependencies.

## Intended compact layout

```text
src/
  app/
    admin/
    miniapp/
  pages/
    access/
    dashboard/
    courses/
    course-management/
    students/
    communications/
    staff/
    miniapp/
  widgets/
    staff-layout/
    student-workspace/
    lesson-review-queue/
  features/
    staff-access/
    course-authoring/
    docx-import/
    student-management/
    answer-review/
    referrals/
    conversations/
    telegram-settings/
    staff-management/
    staff-security/
    miniapp-session/
    miniapp-learning/
    miniapp-conversation/
  entities/
    staff/
    student/
    course/
    learning/
    conversation/
  shared/
    api/
    ui/
    lib/
      telegram-web-app/
      idempotency-key/
    styles/
```

This is a destination map, not a requirement to create every listed slice. Prefer one slice for closely related operations (for example, course authoring) over a separate slice for every button.

## Slice boundaries

- Keep implementation details inside their slice.
- Import another slice through its root `index.ts` public API; do not reach into its private folders.
- Imports within the same slice may use relative paths.
- The Admin application and Telegram Mini App are separate app contexts. Pages, widgets, and features are context-owned: Admin cannot import Mini App slices, and Mini App cannot import Admin pages, widgets, or features.
- `shared` contains reusable technical/UI code, not staff/student/course business rules.
- Keep the two HTML entrypoints and their launch-specific behavior independent.

## Migration compatibility

The remaining root-level files in `src/` are limited to technical entrypoints, stylesheets and declaration files awaiting the final audit. `MiniApp.tsx` and its stylesheet live in `app/miniapp` and `pages/miniapp`; the boundary checker does not permit new application modules at the `src/` root.

API URLs, HTTP methods, payloads, response shapes, staff auth, CSRF, Telegram `initData`, and Mini App session behavior are outside the scope of this architectural foundation and must remain unchanged.

## Verification

Run `npm run check:architecture` in `web/`. The same check is part of frontend CI. Run `npm run typecheck` and `npm run build` after source changes.
