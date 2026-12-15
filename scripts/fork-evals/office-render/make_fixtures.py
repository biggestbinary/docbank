#!/usr/bin/env python3
"""Build the synthetic Office fixtures the eval and the renderpdf tests use.

Run inside the render-pdf image (LibreOffice and python3 installed):

  python3 make_fixtures.py OUTDIR

Every document says only "docbank synthetic <ext> cedar 7319" plus made-up
filler. The legacy .vsd file is a structural placeholder: no tool here writes
real Visio binaries, so it proves detection and inspection, not conversion.
"""
import os, shutil, struct, subprocess, sys, tempfile, zipfile

OFFICE = 'xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"'
TEXT = 'xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"'
TABLE = 'xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0"'
DRAW = 'xmlns:draw="urn:oasis:names:tc:opendocument:xmlns:drawing:1.0"'
SVG = 'xmlns:svg="urn:oasis:names:tc:opendocument:xmlns:svg-compatible:1.0"'
FO = 'xmlns:fo="urn:oasis:names:tc:opendocument:xmlns:xsl-fo-compatible:1.0"'
STYLE = 'xmlns:style="urn:oasis:names:tc:opendocument:xmlns:style:1.0"'


def sentence(ext, n):
    return f"docbank synthetic {ext} cedar 7319 part {n}"


def fodt(ext):
    body = (f'<text:p>{sentence(ext, 1)}</text:p>'
            '<text:p text:style-name="Break">second page filler quartz lantern</text:p>')
    return (f'<?xml version="1.0" encoding="UTF-8"?><office:document {OFFICE} {TEXT} {STYLE} {FO} '
            'office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.text">'
            '<office:automatic-styles><style:style style:name="Break" style:family="paragraph">'
            '<style:paragraph-properties fo:break-before="page"/></style:style></office:automatic-styles>'
            f'<office:body><office:text>{body}</office:text></office:body></office:document>')


def fods(ext):
    rows = ''.join(f'<table:table-row><table:table-cell office:value-type="string"><text:p>{sentence(ext, i)}</text:p></table:table-cell></table:table-row>' for i in (1, 2))
    return (f'<?xml version="1.0" encoding="UTF-8"?><office:document {OFFICE} {TEXT} {TABLE} '
            'office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.spreadsheet">'
            f'<office:body><office:spreadsheet><table:table table:name="Sheet 1">{rows}</table:table>'
            '</office:spreadsheet></office:body></office:document>')


def fodp(ext):
    pages = ''.join(
        f'<draw:page draw:name="Slide {i}"><draw:frame svg:x="1cm" svg:y="1cm" svg:width="20cm" svg:height="3cm">'
        f'<draw:text-box><text:p>{sentence(ext, i)}</text:p></draw:text-box></draw:frame></draw:page>' for i in (1, 2))
    return (f'<?xml version="1.0" encoding="UTF-8"?><office:document {OFFICE} {TEXT} {DRAW} {SVG} '
            'office:version="1.3" office:mimetype="application/vnd.oasis.opendocument.presentation">'
            f'<office:body><office:presentation>{pages}</office:presentation></office:body></office:document>')


def soffice(src, fmt, outdir):
    profile = tempfile.mkdtemp()
    subprocess.run(['soffice', f'-env:UserInstallation=file://{profile}', '--headless', '--norestore',
                    '--convert-to', fmt, '--outdir', outdir, src], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    shutil.rmtree(profile, ignore_errors=True)


def write(path, data, mode='w'):
    with open(path, mode) as f:
        f.write(data)


def zipwrite(path, entries):
    with zipfile.ZipFile(path, 'w', zipfile.ZIP_DEFLATED) as z:
        for name, data in entries:
            info = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            z.writestr(info, data)


def docm_from_docx(docx, docm):
    """Re-label a LibreOffice .docx as macro-enabled and attach a payload part.

    The payload is not a real VBA project. It is a distinctive blob that must
    never run and never reach the normalized document.
    """
    with zipfile.ZipFile(docx) as z:
        entries = [(n, z.read(n)) for n in z.namelist()]
    out = []
    for name, data in entries:
        if name == '[Content_Types].xml':
            text = data.decode()
            text = text.replace('application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml',
                                'application/vnd.ms-word.document.macroEnabled.main+xml')
            text = text.replace('</Types>', '<Default Extension="bin" ContentType="application/vnd.ms-office.vbaProject"/></Types>') \
                if 'Extension="bin"' not in text else text
            data = text.encode()
        if name == 'word/_rels/document.xml.rels':
            text = data.decode().replace('</Relationships>',
                '<Relationship Id="rIdVba" Type="http://schemas.microsoft.com/office/2006/relationships/vbaProject" Target="vbaProject.bin"/></Relationships>')
            data = text.encode()
        out.append((name, data))
    out.append(('word/vbaProject.bin', b'SYNTHETIC-MACRO-PAYLOAD-NEVER-RUN\x00' * 8))
    zipwrite(docm, out)


def vsdx(path, ext):
    ct = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
          '<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">'
          '<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>'
          '<Default Extension="xml" ContentType="application/xml"/>'
          '<Override PartName="/visio/document.xml" ContentType="application/vnd.ms-visio.drawing.main+xml"/>'
          '<Override PartName="/visio/pages/pages.xml" ContentType="application/vnd.ms-visio.pages+xml"/>'
          '<Override PartName="/visio/pages/page1.xml" ContentType="application/vnd.ms-visio.page+xml"/>'
          '</Types>')
    rels = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
            '<Relationship Id="rId1" Type="http://schemas.microsoft.com/visio/2010/relationships/document" Target="visio/document.xml"/>'
            '</Relationships>')
    doc = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
           '<VisioDocument xmlns="http://schemas.microsoft.com/office/visio/2012/main" '
           'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"/>')
    docrels = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
               '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
               '<Relationship Id="rId1" Type="http://schemas.microsoft.com/visio/2010/relationships/pages" Target="pages/pages.xml"/>'
               '</Relationships>')
    pages = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
             '<Pages xmlns="http://schemas.microsoft.com/office/visio/2012/main" '
             'xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">'
             '<Page ID="0" Name="Page-1"><PageSheet><Cell N="PageWidth" V="8.5"/><Cell N="PageHeight" V="11"/></PageSheet>'
             '<Rel r:id="rId1"/></Page></Pages>')
    pagerels = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
                '<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">'
                '<Relationship Id="rId1" Type="http://schemas.microsoft.com/visio/2010/relationships/page" Target="page1.xml"/>'
                '</Relationships>')
    page = ('<?xml version="1.0" encoding="UTF-8" standalone="yes"?>'
            '<PageContents xmlns="http://schemas.microsoft.com/office/visio/2012/main"><Shapes>'
            '<Shape ID="1" Type="Shape"><Cell N="PinX" V="2"/><Cell N="PinY" V="5"/><Cell N="Width" V="4"/><Cell N="Height" V="1"/>'
            f'<Text>{sentence(ext, 1)}</Text></Shape></Shapes></PageContents>')
    zipwrite(path, [('[Content_Types].xml', ct), ('_rels/.rels', rels), ('visio/document.xml', doc),
                    ('visio/_rels/document.xml.rels', docrels), ('visio/pages/pages.xml', pages),
                    ('visio/pages/_rels/pages.xml.rels', pagerels), ('visio/pages/page1.xml', page)])


def compound(path, stream_names):
    """Minimal valid compound file whose directory lists the given root streams."""
    free, end, fat_sector = 0xffffffff, 0xfffffffe, 0xfffffffd
    content = bytearray(3 * 512)
    view = memoryview(content)
    header = view[:512]
    header[0:8] = bytes([0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1])
    struct.pack_into('<HHHH', header, 24, 0x3e, 3, 0xfffe, 9)
    struct.pack_into('<H', header, 32, 6)
    struct.pack_into('<I', header, 44, 1)
    struct.pack_into('<I', header, 48, 1)
    struct.pack_into('<I', header, 56, 4096)
    struct.pack_into('<I', header, 60, end)
    struct.pack_into('<I', header, 68, end)
    for off in range(76, 512, 4):
        struct.pack_into('<I', header, off, free)
    struct.pack_into('<I', header, 76, 0)
    fat = view[512:1024]
    for off in range(0, 512, 4):
        struct.pack_into('<I', fat, off, free)
    struct.pack_into('<I', fat, 0, fat_sector)
    struct.pack_into('<I', fat, 4, end)
    directory = view[1024:]

    def entry(buf, name, kind):
        encoded = name.encode('utf-16-le')
        buf[0:len(encoded)] = encoded
        struct.pack_into('<H', buf, 64, len(encoded) + 2)
        buf[66] = kind
        buf[67] = 1
        struct.pack_into('<III', buf, 68, free, free, free)

    entry(directory[0:128], 'Root Entry', 5)
    if stream_names:
        struct.pack_into('<I', directory, 76, 1)
    for i, name in enumerate(stream_names):
        e = directory[(i + 1) * 128:(i + 2) * 128]
        entry(e, name, 2)
        if i + 1 < len(stream_names):
            struct.pack_into('<I', e, 72, i + 2)
    write(path, bytes(content), 'wb')


def main(out):
    os.makedirs(out, exist_ok=True)
    work = tempfile.mkdtemp()
    write(f'{work}/s.fodt', fodt('writer'))
    write(f'{work}/s.fods', fods('calc'))
    write(f'{work}/s.fodp', fodp('impress'))
    stage = tempfile.mkdtemp()
    for src, fmts in (('s.fodt', ['docx', 'odt', 'rtf', 'doc:MS Word 97']),
                      ('s.fods', ['ods', 'xls:MS Excel 97']),
                      ('s.fodp', ['odp', 'ppt:MS PowerPoint 97'])):
        for fmt in fmts:
            soffice(f'{work}/{src}', fmt, stage)
    names = {'s.docx': 'synthetic.docx', 's.odt': 'synthetic.odt', 's.rtf': 'synthetic.rtf', 's.doc': 'synthetic.doc',
             's.ods': 'synthetic.ods', 's.xls': 'synthetic.xls', 's.odp': 'synthetic.odp', 's.ppt': 'synthetic.ppt'}
    for old, new in names.items():
        shutil.copy(f'{stage}/{old}', f'{out}/{new}')
    docm_from_docx(f'{out}/synthetic.docx', f'{out}/synthetic.docm')
    vsdx(f'{out}/synthetic.vsdx', 'vsdx')
    compound(f'{out}/synthetic.vsd', ['VisioDocument'])
    for path in sorted(os.listdir(out)):
        print(path, os.path.getsize(f'{out}/{path}'))


if __name__ == '__main__':
    main(sys.argv[1])
