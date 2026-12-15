#!/usr/bin/env python3
"""Validate BuildKit SPDX SBOM and SLSA provenance in OCI image indexes."""
from __future__ import annotations

import hashlib
import json
import sys
import tarfile
from pathlib import Path
from typing import Any

OCI_INDEX = "application/vnd.oci.image.index.v1+json"
OCI_MANIFEST = "application/vnd.oci.image.manifest.v1+json"
ATTESTATION_MANIFEST = "application/vnd.docker.attestation.manifest.v1+json"
IN_TOTO_LAYER = "application/vnd.in-toto+json"
ATTESTATION_TYPE = "vnd.docker.reference.type"
ATTESTATION_REFERENCE = "vnd.docker.reference.digest"


def read_member(archive: tarfile.TarFile, name: str) -> bytes:
    member = archive.extractfile(name)
    if member is None:
        raise ValueError(f"OCI archive is missing {name}")
    return member.read()


def blob_path(digest: str) -> str:
    try:
        algorithm, value = digest.split(":", 1)
    except ValueError as exc:
        raise ValueError(f"Invalid OCI digest: {digest!r}") from exc
    if algorithm != "sha256" or len(value) != 64:
        raise ValueError(f"Unsupported OCI blob digest: {digest}")
    return f"blobs/{algorithm}/{value}"


def read_blob(archive: tarfile.TarFile, descriptor: dict[str, Any]) -> bytes:
    digest = str(descriptor.get("digest", ""))
    data = read_member(archive, blob_path(digest))
    expected_size = descriptor.get("size")
    if expected_size is not None and len(data) != expected_size:
        raise ValueError(f"OCI blob size mismatch for {digest}: expected {expected_size}, got {len(data)}")
    actual = hashlib.sha256(data).hexdigest()
    if actual != digest.split(":", 1)[1]:
        raise ValueError(f"OCI blob digest mismatch: {digest}")
    return data


def read_json_blob(archive: tarfile.TarFile, descriptor: dict[str, Any]) -> dict[str, Any]:
    try:
        value = json.loads(read_blob(archive, descriptor))
    except json.JSONDecodeError as exc:
        raise ValueError(f"Invalid JSON in OCI blob {descriptor.get('digest')}") from exc
    if not isinstance(value, dict):
        raise ValueError(f"OCI JSON blob is not an object: {descriptor.get('digest')}")
    return value


def walk_index(
    archive: tarfile.TarFile,
    descriptors: list[dict[str, Any]],
    image_digests: set[str],
    attestations: list[tuple[dict[str, Any], dict[str, Any]]],
    visited_indexes: set[str],
) -> None:
    for descriptor in descriptors:
        digest = str(descriptor.get("digest", ""))
        media_type = str(descriptor.get("mediaType", ""))
        annotations = descriptor.get("annotations") or {}
        if annotations.get(ATTESTATION_TYPE) == "attestation-manifest" or descriptor.get("artifactType") == ATTESTATION_MANIFEST:
            manifest = read_json_blob(archive, descriptor)
            attestations.append((descriptor, manifest))
            continue
        if media_type == OCI_INDEX:
            if digest in visited_indexes:
                raise ValueError(f"Cycle detected in nested OCI index: {digest}")
            visited_indexes.add(digest)
            nested = read_json_blob(archive, descriptor)
            nested_descriptors = nested.get("manifests")
            if not isinstance(nested_descriptors, list):
                raise ValueError(f"Nested OCI index has no manifests array: {digest}")
            walk_index(archive, nested_descriptors, image_digests, attestations, visited_indexes)
        elif media_type == OCI_MANIFEST:
            image_digests.add(digest)
        else:
            raise ValueError(f"Unexpected descriptor media type {media_type!r} for {digest}")


def validate(path: Path) -> tuple[int, int, int]:
    with tarfile.open(path, "r:*") as archive:
        try:
            index = json.loads(read_member(archive, "index.json"))
        except json.JSONDecodeError as exc:
            raise ValueError(f"{path.name}: invalid OCI index.json") from exc
        if index.get("schemaVersion") != 2 or not isinstance(index.get("manifests"), list):
            raise ValueError(f"{path.name}: invalid OCI image index")

        image_digests: set[str] = set()
        attestations: list[tuple[dict[str, Any], dict[str, Any]]] = []
        walk_index(archive, index["manifests"], image_digests, attestations, set())
        if not image_digests:
            raise ValueError(f"{path.name}: no runnable image manifest found")
        if not attestations:
            raise ValueError(f"{path.name}: no BuildKit attestation manifests found")

        sboms = 0
        provenances = 0
        for descriptor, manifest in attestations:
            annotations = descriptor.get("annotations") or {}
            referenced_image = annotations.get(ATTESTATION_REFERENCE)
            if referenced_image not in image_digests:
                raise ValueError(
                    f"{path.name}: attestation does not reference an image manifest in the same OCI index: {referenced_image!r}"
                )
            if manifest.get("mediaType") != OCI_MANIFEST:
                raise ValueError(f"{path.name}: attestation descriptor points to a non-OCI manifest")
            if manifest.get("artifactType") != ATTESTATION_MANIFEST:
                raise ValueError(f"{path.name}: unexpected attestation artifactType {manifest.get('artifactType')!r}")

            for layer in manifest.get("layers", []):
                if layer.get("mediaType") != IN_TOTO_LAYER:
                    continue
                try:
                    statement = json.loads(read_blob(archive, layer))
                except json.JSONDecodeError as exc:
                    raise ValueError(f"{path.name}: invalid in-toto statement in {layer.get('digest')}") from exc
                if not isinstance(statement, dict) or not str(statement.get("_type", "")).startswith("https://in-toto.io/Statement/"):
                    raise ValueError(f"{path.name}: attestation layer is not an in-toto statement")

                predicate_type = str(statement.get("predicateType", "")).lower()
                predicate = statement.get("predicate") or {}
                if predicate_type == "https://spdx.dev/document":
                    if not predicate.get("spdxVersion") or not predicate.get("packages"):
                        raise ValueError(f"{path.name}: SPDX SBOM is missing version or package inventory")
                    sboms += 1
                elif predicate_type.startswith("https://slsa.dev/provenance/"):
                    definition = predicate.get("buildDefinition") or {}
                    resolved = definition.get("resolvedDependencies") or []
                    if not definition.get("buildType") or not resolved or not predicate.get("runDetails"):
                        raise ValueError(f"{path.name}: SLSA provenance is missing build definition or resolved dependencies")
                    provenances += 1

        if sboms < 1 or provenances < 1:
            raise ValueError(
                f"{path.name}: expected at least one SPDX SBOM and one SLSA provenance statement; found {sboms} and {provenances}"
            )
        return len(image_digests), sboms, provenances


def main() -> None:
    if len(sys.argv) < 2:
        raise SystemExit("Usage: verify_oci_attestations.py IMAGE.oci.tar [IMAGE.oci.tar ...]")
    for raw_path in sys.argv[1:]:
        path = Path(raw_path)
        images, sboms, provenances = validate(path)
        print(
            f"{path.name}: verified {images} image manifest(s), "
            f"{sboms} SPDX SBOM and {provenances} SLSA provenance attestation(s)."
        )


if __name__ == "__main__":
    main()
