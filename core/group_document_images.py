"""Render PDF pages or extract embedded images inside the offline document sandbox."""
import base64
import io
import json
import posixpath
import shutil
import subprocess
import sys
import zipfile

from PIL import Image, ImageOps


def document_images(stream, start):
    if stream.getbuffer()[:4] == b"%PDF":
        from pypdf import PdfReader

        pages = PdfReader(stream).pages
        for index in range(start - 1, min(start + 3, len(pages))):
            if shutil.which("pdftoppm"):
                page = str(index + 1)
                try:
                    result = subprocess.run(
                        ["pdftoppm", "-f", page, "-l", page, "-singlefile", "-scale-to", "1440", "-jpeg", "-"],
                        input=stream.getvalue(), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                        timeout=5, check=True,
                    )
                    if result.stdout.startswith(b"\xff\xd8"):
                        yield index + 1, result.stdout
                        continue
                except (OSError, subprocess.SubprocessError):
                    pass
            for image in pages[index].images:
                yield 0, image.data
    elif zipfile.is_zipfile(stream):
        with zipfile.ZipFile(stream) as archive:
            entries = [i for i in archive.infolist()
                       if i.filename.startswith(("word/media/", "ppt/media/", "xl/media/", "Pictures/"))
                       and i.file_size <= 10 << 20]
            if "ppt/presentation.xml" in archive.namelist():
                from defusedxml.ElementTree import fromstring

                def relationships(path):
                    parent, base = posixpath.split(path)
                    key = posixpath.join(parent, "_rels", base + ".rels")
                    if key not in archive.namelist() or archive.getinfo(key).file_size > 2 << 20:
                        return {}
                    return {item.get("Id"): posixpath.normpath(posixpath.join(
                        parent, item.get("Target", ""))).lstrip("/")
                        for item in fromstring(archive.read(key)) if item.get("TargetMode") != "External"}

                path = "ppt/presentation.xml"
                if archive.getinfo(path).file_size > 2 << 20:
                    return
                targets = relationships(path)
                slides = [targets.get(next((v for k,v in node.attrib.items() if k.endswith("}id")), ""))
                          for node in fromstring(archive.read(path)).iter() if node.tag.endswith("}sldId")]
                media = {entry.filename: entry for entry in entries}
                for page, slide in enumerate(slides[start-1:start+3], start):
                    if slide and slide.startswith("ppt/slides/"):
                        for target in relationships(slide).values():
                            if target in media:
                                yield page, archive.read(media[target])
                return
            for item in entries[start - 1:start + 15]:
                yield 0, archive.read(item)


images = []
start = max(1, int(sys.argv[1])) if len(sys.argv) > 1 else 1
for index, (page, raw) in enumerate(document_images(io.BytesIO(sys.stdin.buffer.read()), start)):
    if index >= 16:
        break
    try:
        with Image.open(io.BytesIO(raw), formats=("JPEG", "PNG", "WEBP", "GIF", "TIFF")) as image:
            if min(image.size) < 64 or image.width * image.height > 16_000_000:
                continue
            image.thumbnail((1440, 1440))
            out = io.BytesIO()
            ImageOps.exif_transpose(image).convert("RGB").save(out, format="JPEG", quality=88)
            images.append(dict(page=page, jpeg=base64.b64encode(out.getvalue()).decode("ascii")))
    except (OSError, ValueError):
        continue
    if len(images) == 4:
        break

json.dump(images, sys.stdout)
