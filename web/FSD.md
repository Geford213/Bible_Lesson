# Frontend architecture: Feature-Sliced Design

This repository uses a deliberately compact FSD layout. Create a folder only when a real slice or shared segment is introduced; do not add empty folders or split a small responsibility into artificial modules.

## Layers and dependency direction

Allowed dependency direction: `app -> pages -> widgets -> features -> entities -> shared`. A layer may depend on lower layers to its right, but never on a higher layer to its left. `shared` has no business-domain dependencies.

## Intended compact layout

```text
src/
  app/
    admin/
      main.tsx
    miniapp/
      main.tsx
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
      index.ts
      management.css
    types/
      vite-env.d.ts
```

This is a destination map, not a requirement to create every listed slice. Prefer one slice for closely related operations (for example, course authoring) over a separate slice for every button.

## Slice boundaries

- Keep implementation details inside their slice.
- Import another slice through its root `index.ts` public API; do not reach into its private folders.
- Imports within the same slice may use relative paths.
- The Admin application and Telegram Mini App are separate app contexts. Pages, widgets, and features are context-owned: Admin cannot import Mini App slices, and Mini App cannot import Admin pages, widgets, or features.
- `shared` contains reusable technical/UI code, not staff/student/course business rules.
- Keep the two HTML entrypoints and their launch-specific behavior independent.

## Entry points and styles

- `index.html` boots `app/admin/main.tsx`; `miniapp.html` boots `app/miniapp/main.tsx`.
- Each application owns its bootstrap file and global styles inside its own `app` slice.
- Page and feature styles stay with the slice that owns them. Shared management styles are exposed through `shared/styles/index.ts`.
- All application source files and stylesheets belong to an FSD layer. The `src/` root contains no legacy modules.

## Verification

Run the following commands in `web/`:

- `npm ci`
- `npm run check:architecture` - layer boundaries, public APIs, app isolation, import resolution, cycles, and entrypoint reachability.
- `npm run typecheck`
- `npm run build`
- `npm run test:e2e` for the separately configured Playwright Mini App and Admin end-to-end suite.

The dependency, architecture, TypeScript, production build, and Docker Compose checks run in GitHub Actions. Playwright E2E remains a separate manual workflow and is not part of the fast CI run.
