# DOCX import security

## Scope and trust boundary

The preview and import endpoints accept a single DOCX supplied by an authenticated administrator. The routes live under the protected `/api/v1/staff/admin/` namespace and additionally use the sensitive content-write limiter. The protected staff namespace applies session, CSRF, and role checks. Preview responses and validation errors are marked `Cache-Control: no-store`.

The server treats the browser filename, extension, MIME headers, ZIP directory, XML, and lesson content as untrusted. Client-side checks are usability hints only; all enforcement happens on the server.

## Upload controls

- Only `multipart/form-data` with exactly one part named `document` and a `.docx` filename is accepted.
- The raw upload is capped at 8 MiB. The request body has a separate 64 KiB multipart-overhead allowance.
- Extra fields/files and multipart transfer-encoding transformations are rejected.
- The DOCX parser reads the multipart stream directly, avoiding a second full-size in-memory copy. It does not write uploaded content or ZIP entries to disk.

## ZIP / OOXML controls

- The archive is capped at 8 MiB, 256 entries, 4 MiB per uncompressed entry, and 16 MiB total declared uncompressed data.
- Encrypted entries, unsupported compression methods, invalid UTF-8 names, traversal/absolute/backslash/colon paths, case-insensitive duplicate paths, symlinks, and special files are rejected.
- Macro, OLE, ActiveX, embedded-object, and custom-UI package parts are not accepted.
- A valid package must contain `[Content_Types].xml`, `_rels/.rels`, and `word/document.xml`. Content types and relationship documents are parsed strictly; the root office-document relationship must point to the expected internal document part.
- External relationships that could load templates, images, or embedded content are rejected. External hyperlinks are tolerated only as inert metadata and are never followed or fetched.
- Each XML part is bounded by token-count and nesting-depth limits. DTDs and non-XML processing instructions are rejected.

## Document parsing and persistence

- The main part must be a WordprocessingML `document` in the official namespace and contain a `body`.
- Only paragraphs and text inside the main document body are extracted; unrelated XML parts and text outside the body are ignored.
- Extracted text is capped at 1 MiB. Lesson parsing applies its own limits for titles, questions, options, fields, and Bible references.
- Import validates the complete lesson structure before calling the authoring service. Successful imports remain drafts; upload does not publish a lesson.
- The application stores the parsed lesson data, not the original DOCX archive, and does not resolve or render external resources.

## Regression coverage

The DOCX parser tests cover malformed ZIP/XML, missing OOXML metadata, DTDs, macros/embedded objects, traversal and duplicate paths, external relationships, wrong WordprocessingML namespaces, XML depth/token limits, extracted-text limits, and valid paragraph extraction. HTTP tests cover role-gated access, content type and size handling, exactly-one-part enforcement, and rejection of transfer-encoded multipart parts.
