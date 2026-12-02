#!/usr/bin/env python3
"""Build and verify Riftboard's deterministic Windows resources without third-party tools.

The checked-in AMD64 COFF .syso is automatically included by Go's Windows linker.
This adds honest product metadata, a project icon and least-privilege manifest;
it does not code-sign the application or make an antivirus-clearance claim.
"""
from __future__ import annotations

import argparse
import hashlib
import json
from pathlib import Path
import struct
import xml.etree.ElementTree as ET

ROOT = Path(__file__).resolve().parents[1]
VERSION = (1, 5, 10, 0)
LANG = 0x0409
CODEPAGE = 1200
MANIFEST = b'''<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <assemblyIdentity version="1.5.10.0" processorArchitecture="amd64" name="Riftboard.Companion" type="win32"/>
  <description>Riftboard Companion</description>
  <trustInfo xmlns="urn:schemas-microsoft-com:asm.v3">
    <security><requestedPrivileges><requestedExecutionLevel level="asInvoker" uiAccess="false"/></requestedPrivileges></security>
  </trustInfo>
  <dependency><dependentAssembly><assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="amd64" publicKeyToken="6595b64144ccf1df" language="*"/></dependentAssembly></dependency>
  <compatibility xmlns="urn:schemas-microsoft-com:compatibility.v1"><application><supportedOS Id="{8e0f7a12-bfb3-4fe8-b9a5-48fd50a15a9a}"/></application></compatibility>
  <application xmlns="urn:schemas-microsoft-com:asm.v3"><windowsSettings><dpiAware xmlns="http://schemas.microsoft.com/SMI/2005/WindowsSettings">true</dpiAware></windowsSettings></application>
</assembly>
'''
STRINGS = {
    "CompanyName": "Riftboard",
    "FileDescription": "Riftboard League of Legends scoreboard companion",
    "FileVersion": "1.5.10.0",
    "InternalName": "Riftboard",
    "OriginalFilename": "Riftboard.exe",
    "ProductName": "Riftboard Companion",
    "ProductVersion": "1.5.10",
}


def align4(n: int) -> int:
    return (n + 3) & ~3


def padded(data: bytes) -> bytes:
    return data + b"\0" * (align4(len(data)) - len(data))


def u16(text: str) -> bytes:
    return (text + "\0").encode("utf-16-le")


def version_block(key: str, value: bytes = b"", children: bytes = b"", *, text: bool = True) -> bytes:
    value_length = len(value) // 2 if text else len(value)
    data = padded(struct.pack("<HHH", 0, value_length, int(text)) + u16(key))
    data += value
    if children:
        data = padded(data) + children
    return struct.pack("<H", len(data)) + data[2:]


def version_info() -> bytes:
    major, minor, patch, revision = VERSION
    fixed = struct.pack("<13I", 0xFEEF04BD, 0x00010000,
                        (major << 16) | minor, (patch << 16) | revision,
                        (major << 16) | minor, (patch << 16) | revision,
                        0x3F, 0, 0x00040004, 1, 0, 0, 0)
    string_children = b"".join(padded(version_block(key, u16(value))) for key, value in STRINGS.items())
    string_table = version_block("040904B0", children=string_children)
    strings = version_block("StringFileInfo", children=padded(string_table))
    translation = version_block("Translation", struct.pack("<HH", LANG, CODEPAGE), text=False)
    variables = version_block("VarFileInfo", children=padded(translation))
    return version_block("VS_VERSION_INFO", fixed, padded(strings) + padded(variables), text=False)


def icon_bitmap(size: int) -> bytes:
    """A small original geometric project mark: gold diamond on a dark tile."""
    pixels = bytearray()
    center = (size - 1) / 2
    radius = size * 0.34
    border = max(1.0, size * 0.055)
    for y in reversed(range(size)):
        for x in range(size):
            distance = abs(x - center) + abs(y - center)
            if radius - border <= distance <= radius:
                r, g, b = 211, 180, 114
            elif distance < radius - border:
                r, g, b = 31, 48, 57
            else:
                r, g, b = 17, 22, 31
            pixels.extend((b, g, r, 255))
    mask_stride = ((size + 31) // 32) * 4
    mask = b"\0" * (mask_stride * size)
    dib = struct.pack("<IiiHHIIiiII", 40, size, size * 2, 1, 32, 0, len(pixels), 0, 0, 0, 0)
    return dib + bytes(pixels) + mask


def icons() -> tuple[bytes, bytes, dict[int, bytes]]:
    images = {index: icon_bitmap(size) for index, size in enumerate((32, 48, 64), 1)}
    sizes = (32, 48, 64)
    header = struct.pack("<HHH", 0, 1, len(images))
    ico_entries = bytearray()
    group_entries = bytearray()
    position = 6 + 16 * len(images)
    for index, size in enumerate(sizes, 1):
        image = images[index]
        ico_entries.extend(struct.pack("<BBBBHHII", size, size, 0, 0, 1, 32, len(image), position))
        group_entries.extend(struct.pack("<BBBBHHIH", size, size, 0, 0, 1, 32, len(image), index))
        position += len(image)
    return header + bytes(ico_entries) + b"".join(images.values()), header + bytes(group_entries), images


def make_resources() -> tuple[dict[tuple[int, int, int], tuple[bytes, int]], bytes]:
    ico, group, images = icons()
    records = {(3, number, LANG): (image, 0) for number, image in images.items()}
    records[(14, 1, LANG)] = (group, 0)
    records[(16, 1, LANG)] = (version_info(), CODEPAGE)
    records[(24, 1, LANG)] = (MANIFEST, 65001)
    return records, ico


def coff_resource(records: dict[tuple[int, int, int], tuple[bytes, int]]) -> bytes:
    tree: dict = {}
    for key in sorted(records):
        typ, name, language = key
        tree.setdefault(typ, {}).setdefault(name, {})[language] = key
    directories: list[tuple[int, dict]] = []
    cursor = 0
    directory_offsets: dict[int, int] = {}

    def allocate(node: dict) -> None:
        nonlocal cursor
        directory_offsets[id(node)] = cursor
        directories.append((cursor, node))
        cursor += 16 + len(node) * 8
        for child in node.values():
            if isinstance(child, dict):
                allocate(child)
    allocate(tree)
    data_entry_offsets: dict[tuple[int, int, int], int] = {}
    for key in sorted(records):
        data_entry_offsets[key] = cursor
        cursor += 16
    data = bytearray(cursor)
    for offset, node in directories:
        struct.pack_into("<IIHHHH", data, offset, 0, 0, 0, 0, 0, len(node))
        for index, (number, child) in enumerate(sorted(node.items())):
            destination = directory_offsets[id(child)] | 0x80000000 if isinstance(child, dict) else data_entry_offsets[child]
            struct.pack_into("<II", data, offset + 16 + index * 8, number, destination)
    relocations = []
    for key in sorted(records):
        content, codepage = records[key]
        data.extend(b"\0" * (align4(len(data)) - len(data)))
        payload_offset = len(data)
        data.extend(content)
        entry_offset = data_entry_offsets[key]
        struct.pack_into("<IIII", data, entry_offset, payload_offset, len(content), codepage, 0)
        relocations.append(struct.pack("<IIH", entry_offset, 0, 0x0003))  # IMAGE_REL_AMD64_ADDR32NB
    data = bytearray(padded(bytes(data)))
    relocation_blob = b"".join(relocations)
    raw_offset = 20 + 40
    relocation_offset = raw_offset + len(data)
    symbols_offset = relocation_offset + len(relocation_blob)
    header = struct.pack("<HHIIIHH", 0x8664, 1, 0, symbols_offset, 2, 0, 0)
    section = struct.pack("<8sIIIIIIHHI", b".rsrc\0\0\0", 0, 0, len(data), raw_offset,
                          relocation_offset, 0, len(relocations), 0, 0x40300040)
    symbol = struct.pack("<8sIhHBB", b".rsrc\0\0\0", 0, 1, 0, 3, 1)
    auxiliary = struct.pack("<IHHIhBBH", len(data), len(relocations), 0, 0, 0, 0, 0, 0)
    string_table = struct.pack("<I", 4)
    return header + section + data + relocation_blob + symbol + auxiliary + string_table


def parse_version(data: bytes, offset: int = 0) -> dict:
    length, value_length, kind = struct.unpack_from("<HHH", data, offset)
    assert length >= 8 and offset + length <= len(data)
    end = offset + 6
    while data[end:end + 2] != b"\0\0":
        end += 2
    key = data[offset + 6:end].decode("utf-16-le")
    start_value = align4(end + 2)
    value_bytes = value_length * 2 if kind else value_length
    value = data[start_value:start_value + value_bytes]
    assert len(value) == value_bytes
    children = []
    child_offset = align4(start_value + value_bytes)
    while child_offset + 6 <= offset + length:
        child = parse_version(data, child_offset)
        children.append(child)
        child_offset = align4(child_offset + child["length"])
    return {"key": key, "length": length, "kind": kind, "value": value, "children": children}


def verify_records(records: dict[tuple[int, int, int], tuple[bytes, int]]) -> dict:
    manifest = ET.fromstring(records[(24, 1, LANG)][0])
    request = manifest.find(".//{urn:schemas-microsoft-com:asm.v3}requestedExecutionLevel")
    assert request is not None and request.attrib == {"level": "asInvoker", "uiAccess": "false"}
    root = parse_version(records[(16, 1, LANG)][0])
    assert root["key"] == "VS_VERSION_INFO"
    fixed = struct.unpack("<13I", root["value"])
    ms, ls = (VERSION[0] << 16) | VERSION[1], (VERSION[2] << 16) | VERSION[3]
    assert fixed[:6] == (0xFEEF04BD, 0x10000, ms, ls, ms, ls)
    fileinfo = next(child for child in root["children"] if child["key"] == "StringFileInfo")
    strings = {child["key"]: child["value"].decode("utf-16-le").rstrip("\0") for child in fileinfo["children"][0]["children"]}
    assert strings == STRINGS
    group = records[(14, 1, LANG)][0]
    assert struct.unpack_from("<HHH", group) == (0, 1, 3)
    for index, size in enumerate((32, 48, 64), 1):
        w, h, _, _, planes, bits, length, identifier = struct.unpack_from("<BBBBHHIH", group, 6 + (index - 1) * 14)
        assert (w, h, planes, bits, identifier) == (size, size, 1, 32, index)
        image = records[(3, index, LANG)][0]
        assert len(image) == length
        assert struct.unpack_from("<IiiHH", image) == (40, size, size * 2, 1, 32)
    return {"resources": len(records), "file_version": ".".join(map(str, VERSION)), "publisher_brand": strings["CompanyName"],
            "requested_execution_level": "asInvoker", "icon_sizes": [32, 48, 64], "code_signing_performed": False}


def read_pe_resources(path: Path) -> dict[tuple[int, int, int], tuple[bytes, int]]:
    data = path.read_bytes()
    assert data[:2] == b"MZ", "Not a Windows executable"
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    assert data[pe:pe + 4] == b"PE\0\0"
    count = struct.unpack_from("<H", data, pe + 6)[0]
    optional_length = struct.unpack_from("<H", data, pe + 20)[0]
    optional = pe + 24
    assert struct.unpack_from("<H", data, optional)[0] == 0x20B, "Expected PE32+"
    resource_rva, resource_size = struct.unpack_from("<II", data, optional + 112 + 2 * 8)
    assert resource_rva and resource_size, "PE has no resources"
    sections = []
    for number in range(count):
        section = optional + optional_length + number * 40
        virtual_size, rva, raw_size, raw_offset = struct.unpack_from("<IIII", data, section + 8)
        sections.append((rva, max(virtual_size, raw_size), raw_offset))
    def physical(rva: int) -> int:
        for base, size, offset in sections:
            if base <= rva < base + size:
                return offset + rva - base
        raise AssertionError(f"Unmapped resource RVA {rva:x}")
    base = physical(resource_rva)
    records = {}
    def walk(offset: int, path: tuple[int, ...]) -> None:
        named, numbered = struct.unpack_from("<HH", data, base + offset + 12)
        assert named == 0, "Unexpected named resource"
        for index in range(numbered):
            number, destination = struct.unpack_from("<II", data, base + offset + 16 + index * 8)
            assert number < 0x80000000
            child_path = path + (number,)
            if destination & 0x80000000:
                walk(destination & 0x7FFFFFFF, child_path)
            else:
                assert len(child_path) == 3
                rva, size, cp, reserved = struct.unpack_from("<IIII", data, base + destination)
                assert reserved == 0
                pos = physical(rva)
                records[child_path] = (data[pos:pos + size], cp)
    walk(0, ())
    return records


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Verify generated files match without changing them")
    parser.add_argument("--verify-pe", type=Path, help="Verify the final Windows EXE contains the exact project resources")
    args = parser.parse_args()
    records, ico = make_resources()
    report = verify_records(records)
    outputs = {ROOT / "riftboard_windows_amd64.syso": coff_resource(records),
               ROOT / "resources/riftboard.ico": ico,
               ROOT / "resources/riftboard.manifest": MANIFEST,
               ROOT / "resources/version-info.json": (json.dumps(STRINGS, indent=2) + "\n").encode()}
    for path, content in outputs.items():
        if args.check:
            assert path.read_bytes() == content, f"Stale generated resource: {path}"
        else:
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(content)
    if args.verify_pe:
        embedded = read_pe_resources(args.verify_pe)
        assert embedded == records, "Final PE resources differ from build inputs"
        pe_bytes = args.verify_pe.read_bytes()
        pe_offset = struct.unpack_from("<I", pe_bytes, 0x3C)[0]
        signature_offset, signature_size = struct.unpack_from("<II", pe_bytes, pe_offset + 24 + 112 + 4 * 8)
        report["authenticode_directory_present"] = bool(signature_offset and signature_size)
        report["verified_executable"] = str(args.verify_pe)
        report["executable_sha256"] = hashlib.sha256(args.verify_pe.read_bytes()).hexdigest()
    report["coff_sha256"] = hashlib.sha256(outputs[ROOT / "riftboard_windows_amd64.syso"]).hexdigest()
    report["generated_files_match"] = True
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
