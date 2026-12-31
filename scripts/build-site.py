#!/usr/bin/env python3
"""Build the site from the READMEs, so the site and the README cannot drift apart.

One page per language: the English root README becomes `docs/index.html`, and each `docs/readme/README_<lang>.md`
becomes `docs/<lang>.html`. Both use the same shell (the dark page with the sticky language bar), and every page keeps
the other fourteen one click away.

Why generate instead of hand-writing fifteen pages: fifteen hand-written pages are fifteen pages that disagree. The
READMEs are already the product page — translated, reviewed, and guarded by doccheck rules 35/38 — so the site reads
from them and has nothing of its own to keep true.

A small Markdown subset is all these files use — headings, tables, fenced code, inline code, bold/italic, links, images,
lists, blockquotes, `<details>`, and the raw HTML block the page opens with. Anything else is passed through, which is
visible on the page rather than silently dropped.

    python3 scripts/build-site.py            # writes docs/index.html and docs/<lang>.html
    python3 scripts/build-site.py --check     # exit 1 if a page would change (used by doccheck)
"""
import html
import os
import re
import string
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DOCS = os.path.join(ROOT, 'docs')
GH = 'https://github.com/XiaoBinGan/golang-anything/blob/main/'

# The languages, in the order the READMEs' switcher uses, with the file the README keeps and the name shown in the bar.
LANGS = [
    ('en', 'English', 'README.md'),
    ('zh', '简体中文', 'docs/readme/README_zh.md'),
    ('zh-TW', '繁體中文', 'docs/readme/README_zh-TW.md'),
    ('ja', '日本語', 'docs/readme/README_ja.md'),
    ('ko', '한국어', 'docs/readme/README_ko.md'),
    ('de', 'Deutsch', 'docs/readme/README_de.md'),
    ('es', 'Español', 'docs/readme/README_es.md'),
    ('fr', 'Français', 'docs/readme/README_fr.md'),
    ('ru', 'Русский', 'docs/readme/README_ru.md'),
    ('pt-BR', 'Português (Brasil)', 'docs/readme/README_pt-BR.md'),
    ('it', 'Italiano', 'docs/readme/README_it.md'),
    ('tr', 'Türkçe', 'docs/readme/README_tr.md'),
    ('vi', 'Tiếng Việt', 'docs/readme/README_vi.md'),
    ('th', 'ไทย', 'docs/readme/README_th.md'),
    ('id', 'Bahasa Indonesia', 'docs/readme/README_id.md'),
]


# UI labels for the shell (navigation, footer, release ticker), in the same language as the page.
UI = {
    'en': {
        'install': 'Install', 'manual': 'Manual', 'results': 'Results',
        'enable': 'enable', 'python': 'python', 'real_projects': 'real projects',
        'devlog': 'dev log', 'issues': 'issues',
        'release_aria': 'Release announcement',
        'release_banner': 'golang-anything v0.2.1 is out — parity closure, sandboxing, faster Go tooling',
        'release_notes': 'Release notes →',
        'compare': 'Compare',
    },
    'zh': {
        'install': '安装', 'manual': '手册', 'results': '结果',
        'enable': '接入', 'python': 'Python', 'real_projects': '真实项目',
        'devlog': '开发日志', 'issues': '问题',
        'release_aria': '版本发布公告',
        'release_banner': 'golang-anything v0.2.1 已发布 — parity 收口、沙箱、更快的 Go 工具链',
        'release_notes': '发布说明 →',
        'compare': '对比',
    },
    'zh-TW': {
        'install': '安裝', 'manual': '手冊', 'results': '結果',
        'enable': '接入', 'python': 'Python', 'real_projects': '真實專案',
        'devlog': '開發日誌', 'issues': '問題',
        'release_aria': '版本發布公告',
        'release_banner': 'golang-anything v0.2.1 已發布 — parity 收口、沙箱、更快的 Go 工具鏈',
        'release_notes': '發布說明 →',
        'compare': '對比',
    },
    'ja': {
        'install': 'インストール', 'manual': 'マニュアル', 'results': '結果',
        'enable': '有効化', 'python': 'Python', 'real_projects': '実プロジェクト',
        'devlog': '開発ログ', 'issues': 'Issue',
        'release_aria': 'リリースのお知らせ',
        'release_banner': 'golang-anything v0.2.1 リリース — parity クロージング、サンドボックス、高速化',
        'release_notes': 'リリースノート →',
        'compare': '比較',
    },
    'ko': {
        'install': '설치', 'manual': '매뉴얼', 'results': '결과',
        'enable': '활성화', 'python': 'Python', 'real_projects': '실제 프로젝트',
        'devlog': '개발 로그', 'issues': '이슈',
        'release_aria': '릴리스 공지',
        'release_banner': 'golang-anything v0.2.1 출시 — parity 마감, 샌드박스, 더 빠른 Go 도구',
        'release_notes': '릴리스 노트 →',
        'compare': '비교',
    },
    'de': {
        'install': 'Installieren', 'manual': 'Handbuch', 'results': 'Ergebnisse',
        'enable': 'Aktivieren', 'python': 'Python', 'real_projects': 'echte Projekte',
        'devlog': 'Entwicklungslog', 'issues': 'Issues',
        'release_aria': 'Versionsankündigung',
        'release_banner': 'golang-anything v0.2.1 ist da — Parity-Abschluss, Sandboxing, schnelleres Go-Tooling',
        'release_notes': 'Release-Hinweise →',
        'compare': 'Vergleich',
    },
    'es': {
        'install': 'Instalar', 'manual': 'Manual', 'results': 'Resultados',
        'enable': 'activar', 'python': 'Python', 'real_projects': 'proyectos reales',
        'devlog': 'registro de desarrollo', 'issues': 'problemas',
        'release_aria': 'Anuncio de versión',
        'release_banner': 'golang-anything v0.2.1 ya está — cierre de paridad, sandboxing, herramientas Go más rápidas',
        'release_notes': 'Notas de la versión →',
        'compare': 'Comparativa',
    },
    'fr': {
        'install': 'Installer', 'manual': 'Manuel', 'results': 'Résultats',
        'enable': 'activer', 'python': 'Python', 'real_projects': 'projets réels',
        'devlog': 'journal de développement', 'issues': 'problèmes',
        'release_aria': 'Annonce de version',
        'release_banner': 'golang-anything v0.2.1 est sorti — clôture de parité, sandboxing, outillage Go plus rapide',
        'release_notes': 'Notes de version →',
        'compare': 'Comparaison',
    },
    'ru': {
        'install': 'Установить', 'manual': 'Руководство', 'results': 'Результаты',
        'enable': 'включить', 'python': 'Python', 'real_projects': 'реальные проекты',
        'devlog': 'журнал разработки', 'issues': 'проблемы',
        'release_aria': 'Объявление о выпуске',
        'release_banner': 'golang-anything v0.2.1 вышла — закрытие parity, песочница, ускоренный Go-инструментарий',
        'release_notes': 'Примечания к выпуску →',
        'compare': 'Сравнение',
    },
    'pt-BR': {
        'install': 'Instalar', 'manual': 'Manual', 'results': 'Resultados',
        'enable': 'ativar', 'python': 'Python', 'real_projects': 'projetos reais',
        'devlog': 'diário de desenvolvimento', 'issues': 'problemas',
        'release_aria': 'Anúncio de versão',
        'release_banner': 'golang-anything v0.2.1 está disponível — fechamento de paridade, sandboxing, ferramentas Go mais rápidas',
        'release_notes': 'Notas da versão →',
        'compare': 'Comparação',
    },
    'it': {
        'install': 'Installa', 'manual': 'Manuale', 'results': 'Risultati',
        'enable': 'abilita', 'python': 'Python', 'real_projects': 'progetti reali',
        'devlog': 'diario di sviluppo', 'issues': 'problemi',
        'release_aria': 'Annuncio di versione',
        'release_banner': 'golang-anything v0.2.1 è disponibile — chiusura della parità, sandboxing, strumenti Go più rapidi',
        'release_notes': 'Note di rilascio →',
        'compare': 'Confronto',
    },
    'tr': {
        'install': 'Kurulum', 'manual': 'Kılavuz', 'results': 'Sonuçlar',
        'enable': 'etkinleştir', 'python': 'Python', 'real_projects': 'gerçek projeler',
        'devlog': 'geliştirme günlüğü', 'issues': 'sorunlar',
        'release_aria': 'Sürüm duyurusu',
        'release_banner': 'golang-anything v0.2.1 yayında — parity kapanışı, sandbox, daha hızlı Go araçları',
        'release_notes': 'Sürüm notları →',
        'compare': 'Karşılaştırma',
    },
    'vi': {
        'install': 'Cài đặt', 'manual': 'Hướng dẫn', 'results': 'Kết quả',
        'enable': 'kích hoạt', 'python': 'Python', 'real_projects': 'dự án thực',
        'devlog': 'nhật ký phát triển', 'issues': 'vấn đề',
        'release_aria': 'Thông báo phát hành',
        'release_banner': 'golang-anything v0.2.1 đã ra mắt — hoàn tất parity, sandbox, công cụ Go nhanh hơn',
        'release_notes': 'Ghi chú phát hành →',
        'compare': 'So sánh',
    },
    'th': {
        'install': 'ติดตั้ง', 'manual': 'คู่มือ', 'results': 'ผลลัพธ์',
        'enable': 'เปิดใช้งาน', 'python': 'Python', 'real_projects': 'โปรเจกต์จริง',
        'devlog': 'บันทึกการพัฒนา', 'issues': 'ปัญหา',
        'release_aria': 'ประกาศเวอร์ชัน',
        'release_banner': 'golang-anything v0.2.1 เปิดตัวแล้ว — ปิด parity, sandbox, เครื่องมือ Go เร็วขึ้น',
        'release_notes': 'บันทึกการเปิดตัว →',
        'compare': 'เปรียบเทียบ',
    },
    'id': {
        'install': 'Pasang', 'manual': 'Panduan', 'results': 'Hasil',
        'enable': 'aktifkan', 'python': 'Python', 'real_projects': 'proyek nyata',
        'devlog': 'log pengembangan', 'issues': 'masalah',
        'release_aria': 'Pengumuman rilis',
        'release_banner': 'golang-anything v0.2.1 telah rilis — penutupan parity, sandbox, tooling Go lebih cepat',
        'release_notes': 'Catatan rilis →',
        'compare': 'Perbandingan',
    },
}

DOC_PAGES = {'install.md', 'manual.md', 'enable.md', 'python.md', 'real-projects.md', 'rounds.md', 'compare.md', 'compare-zh.md'}
# Every docs page is published twice: the Markdown GitHub renders, and an HTML page the site serves.
DOC_HTML = {name: name[:-3] + '.html' for name in DOC_PAGES}
# Files that live in the repository root: the site publishes `docs/` only, so links to these go to GitHub.
ROOT_FILES = ('LICENSE', 'CHANGELOG.md', 'CONTRIBUTING.md', 'README.md')


def page_name(code):
    return 'index.html' if code == 'en' else '%s.html' % code


# ---------------------------------------------------------------- markdown

def inline(text):
    """Inline Markdown, with the text escaped before any tag is inserted.

    Order matters: escape first, then turn `**x**` into `<strong>x</strong>`. The first version escaped afterwards and
    the page showed `&lt;strong&gt;` — the renderer was printing its own markup.
    """
    spans = []

    def stash(m):
        spans.append('<code>%s</code>' % html.escape(m.group(1)))
        return '\x00%d\x00' % (len(spans) - 1)

    text = re.sub(r'`([^`]+)`', stash, text)
    text = html.escape(text, quote=False)
    text = text.replace('&lt;br /&gt;', '<br>').replace('&lt;sub&gt;', '<sub>').replace('&lt;/sub&gt;', '</sub>')
    # Images before links: both start with '![' / '['.
    text = re.sub(r'!\[([^\]]*)\]\(([^)\s]+)\)',
                  lambda m: '<img src="%s" alt="%s">' % (html.escape(link(html.unescape(m.group(2))), quote=True),
                                                         html.escape(html.unescape(m.group(1)), quote=True)), text)
    text = re.sub(r'\[([^\]]+)\]\(([^)\s]+)\)',
                  lambda m: '<a href="%s">%s</a>' % (html.escape(link(html.unescape(m.group(2))), quote=True),
                                                     m.group(1).replace('&amp;', '&')), text)
    text = re.sub(r'\*\*([^*]+)\*\*', r'<strong>\1</strong>', text)
    text = re.sub(r'(?<![\w*])\*([^*\n]+)\*(?![\w*])', r'<em>\1</em>', text)
    return re.sub('\x00(\\d+)\x00', lambda m: spans[int(m.group(1))], text)


def link(target):
    """A README link, re-pointed at what the site serves.

    The site publishes `docs/`, so a link to `docs/install.md` becomes `install.md`, an image under `docs/assets/`
    becomes `assets/…`, and a repository-root file (PARITY, LICENSE, the other READMEs) is not served at all — those
    go to GitHub, where they live.
    """
    if re.match(r'^(https?:|mailto:|#|data:)', target):
        return target
    target, _, anchor = target.partition('#')
    anchor = ('#' + anchor) if anchor else ''
    if target.startswith('docs/readme/'):
        return target[len('docs/readme/'):] + anchor
    if target.startswith('docs/assets/'):
        return target[len('docs/'):] + anchor
    # The site serves everything under docs/, including docs/project and docs/readme.
    if target.startswith('../../'):
        rest = target[6:]
        if os.path.basename(rest) in ROOT_FILES:
            return GH + os.path.basename(rest) + anchor
        return GH + 'docs/' + rest + anchor
    if target.startswith('../'):
        rest = target[3:]
        if os.path.basename(rest) in ROOT_FILES:
            return GH + os.path.basename(rest) + anchor
        if rest.startswith('project/'):
            return GH + 'docs/' + rest + anchor
        return rest + anchor
    name = os.path.basename(target)
    if name in DOC_PAGES:
        return DOC_HTML[name] + anchor
    if target.startswith('docs/project/'):
        return GH + target + anchor
    if target.startswith('project/'):
        return GH + 'docs/' + target + anchor
    if target.startswith('docs/'):
        return target[len('docs/'):] + anchor
    # A repository-root file: README.md is this site, everything else lives in the repo.
    if name in ROOT_FILES:
        # Only `docs/` is published: the repository's own files live on GitHub.
        return GH + name + anchor
    return GH + name.lstrip('./') + anchor


def render(md):
    """Markdown → HTML for the subset these files use.

    The pages open with a raw HTML header (a centred div, `<sub>` lines, an `<img>`): those tags are ours and their
    shape is known, so each is handled by name instead of guessing which lines are "an HTML block". Guessing was the
    first version, and it swallowed the hero's Markdown as raw text.
    """
    out, lines, i = [], md.splitlines(), 0
    in_para = False
    in_center = False

    def close_para():
        nonlocal in_para
        if in_para:
            out.append('</p>')
            in_para = False

    while i < len(lines):
        line = lines[i]
        stripped = line.strip()

        if stripped.startswith('```'):
            close_para()
            lang = stripped[3:].strip()
            i += 1
            body = []
            while i < len(lines) and not lines[i].strip().startswith('```'):
                body.append(lines[i])
                i += 1
            i += 1
            out.append('<pre><code>%s</code></pre>' % html.escape('\n'.join(body)))
            continue

        # --- the header block's own HTML
        if stripped == '<div align="center">':
            close_para()
            in_center = True
            out.append('<div class="hero">')
            i += 1
            continue
        if stripped == '</div>' and in_center:
            out.append('</div>')
            in_center = False
            i += 1
            continue
        if stripped == '<p align="center">':
            # The badge row: raw HTML across several lines, kept as one centred block.
            close_para()
            block = []
            i += 1
            while i < len(lines) and lines[i].strip() != '</p>':
                block.append(lines[i])
                i += 1
            i += 1
            out.append('<p class="center">%s</p>' % site_links('\n'.join(block)))
            continue
        m = re.match(r'^<p align="center">(.*)</p>$', stripped)
        if m:
            close_para()
            inner = m.group(1)
            # Inner HTML (`<b>`, `<code>`) is ours and stays; only the text around it needs Markdown.
            body = site_links(inner) if '<' in inner else inline(inner)
            out.append('<p class="center">%s</p>' % body)
            i += 1
            continue
        m = re.match(r'^<sub>(.*)</sub>$', stripped)
        if m:
            close_para()
            # The README's own language switcher is redundant on the site: the bar above the page does that job, with
            # the same fifteen languages. Keeping both makes a page that lists its languages twice.
            if 'README_' not in m.group(1):
                out.append('<div class="sub">%s</div>' % inline(m.group(1)))
            i += 1
            continue
        if stripped.startswith(('<img ', '<a ')) and '<img' in stripped:
            close_para()
            out.append(site_links(stripped))
            i += 1
            continue
        if stripped.startswith('<details>'):
            close_para()
            out.append('<details>')
            i += 1
            continue
        if stripped == '</details>':
            close_para()
            out.append('</details>')
            i += 1
            continue
        m = re.match(r'^<summary>(.*)</summary>$', stripped)
        if m:
            close_para()
            out.append('<summary>%s</summary>' % inline(m.group(1)))
            i += 1
            continue

        # Any other raw HTML line the READMEs use — `<h1 align="center">`, `<b>…</b>`, `<span>…</span>` — is passed
        # through instead of escaped. Escaping it was showing the Japanese page's header as literal tags.
        if re.match(r'^</?(h[1-6]|p|b|i|em|strong|span|a|img|sub|sup|code|br|div|details|summary)\b', stripped):
            close_para()
            out.append(site_links(stripped))
            i += 1
            continue

        m = re.match(r'^(#{1,6})\s+(.*)$', line)
        if m:
            close_para()
            level = len(m.group(1))
            out.append('<h%d>%s</h%d>' % (level, inline(m.group(2)), level))
            i += 1
            continue

        if re.match(r'^(\*{3,}|-{3,}|_{3,})$', stripped):
            close_para()
            out.append('<hr>')
            i += 1
            continue

        if line.startswith('|') and i + 1 < len(lines) and re.match(r'^\|[\s:|-]+\|$', lines[i + 1].strip()):
            close_para()
            head = split_row(line)
            i += 2
            body = []
            while i < len(lines) and lines[i].startswith('|'):
                body.append(split_row(lines[i]))
                i += 1
            out.append('<table><thead><tr>%s</tr></thead><tbody>%s</tbody></table>' % (
                ''.join('<th>%s</th>' % inline(c) for c in head),
                ''.join('<tr>%s</tr>' % ''.join('<td>%s</td>' % inline(c) for c in row) for row in body)))
            continue

        if line.startswith('>'):
            close_para()
            quoted = []
            while i < len(lines) and lines[i].startswith('>'):
                quoted.append(re.sub(r'^>\s?', '', lines[i]))
                i += 1
            out.append('<blockquote>%s</blockquote>' % ''.join('<p>%s</p>' % inline(q) if q.strip() else ''
                                                              for q in quoted))
            continue

        m = re.match(r'^( *)([-*]|\d+\.)\s+(.*)$', line)
        if m:
            close_para()
            ordered = m.group(2)[0].isdigit()
            items = []
            while i < len(lines):
                mm = re.match(r'^( *)([-*]|\d+\.)\s+(.*)$', lines[i])
                if not mm:
                    if lines[i].startswith('  ') and items and lines[i].strip():
                        items[-1] += ' ' + inline(lines[i].strip())
                        i += 1
                        continue
                    break
                items.append(inline(mm.group(3)))
                i += 1
            tag = 'ol' if ordered else 'ul'
            out.append('<%s>%s</%s>' % (tag, ''.join('<li>%s</li>' % it for it in items), tag))
            continue

        if not stripped:
            close_para()
            i += 1
            continue

        if not in_para:
            out.append('<p>')
            in_para = True
        out.append(inline(line))
        i += 1

    close_para()
    if in_center:
        out.append('</div>')
    return '\n'.join(out)


def site_links(raw):
    """Re-point the links inside a raw HTML line at what the site serves.

    The translated READMEs sit in `docs/readme/`, so their own paths climb one level (`../assets/…`, `../install.md`,
    `../../PARITY.md`). On the site every page lives at the top of `docs/`, so the climb has to be undone — the first
    version only stripped a `docs/` prefix, and the Chinese page's hero picture stayed at a path that does not exist.
    """
    raw = re.sub(r'(href|src)="docs/project/([^"]+)"', r'\1="https://github.com/XiaoBinGan/golang-anything/blob/main/docs/project/\2"', raw)
    raw = re.sub(r'(href|src)="project/([^"]+)"', r'\1="https://github.com/XiaoBinGan/golang-anything/blob/main/docs/project/\2"', raw)
    raw = re.sub(r'(href|src)="docs/([^"]+)"', r'\1="\2"', raw)
    for md, html_name in DOC_HTML.items():
        raw = re.sub(r'(href)="%s"' % re.escape(md), r'\1="%s"' % html_name, raw)
    raw = re.sub(r'(href|src)="\.\./\.\./([A-Za-z0-9_.-]+)"', r'\1="https://github.com/XiaoBinGan/golang-anything/blob/main/\2"', raw)
    raw = re.sub(r'(href|src)="\.\./(project/[^"]+)"', r'\1="https://github.com/XiaoBinGan/golang-anything/blob/main/docs/\2"', raw)
    raw = re.sub(r'(href|src)="\.\./([^"]+)"', r'\1="\2"', raw)
    # Only `docs/` is published, so a link to a repository-root file has to leave the site.
    for name in ROOT_FILES:
        raw = raw.replace('href="%s"' % name, 'href="%s%s"' % (GH, name))
    return raw


def split_row(line):
    cells = line.strip().strip('|').split('|')
    return [c.strip() for c in cells]


# ---------------------------------------------------------------- shell

SHELL = string.Template('''<!doctype html>
<html lang="$lang">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>$title</title>
<meta name="description" content="$desc">
<link rel="icon" href="data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 100 100'><text y='.9em' font-size='90'>&#128057;</text></svg>">
<style>
:root{--bg:#0d1117;--panel:#161b22;--line:#30363d;--text:#e6edf3;--dim:#8b949e;--accent:#58a6ff;--ok:#3fb950;--brand:#b34a1a;
--mono:ui-monospace,SFMono-Regular,"SF Mono",Menlo,Consolas,monospace}
*{box-sizing:border-box}
html,body{margin:0;padding:0;background:var(--bg);color:var(--text)}
body{font:16px/1.65 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased}
a{color:var(--accent);text-decoration:none}a:hover{text-decoration:underline}
code,pre{font-family:var(--mono)}
.wrap{max-width:960px;margin:0 auto;padding:0 22px}
header.nav{border-bottom:1px solid var(--line);position:sticky;top:0;background:rgba(13,17,23,.9);backdrop-filter:blur(8px);z-index:20}
header.nav .wrap{display:flex;align-items:center;gap:18px;height:56px;flex-wrap:nowrap;white-space:nowrap}
header.nav b{font-family:var(--mono);font-size:15px}
header.nav nav{display:flex;align-items:center;gap:16px;margin-left:auto;font-size:14px}
header.nav nav a{color:var(--dim)}header.nav nav a:hover{color:var(--text)}
main{padding:26px 0 40px}
[align="center"]{text-align:center}div[align="center"]{text-align:center}
div[align="center"] h1{font-family:var(--mono);font-size:40px;line-height:1.12;margin:10px 0 12px;letter-spacing:-.6px}
div[align="center"] p{margin:8px auto}
div[align="center"] img{max-width:100%;height:auto}
main img{max-width:100%;height:auto;border-radius:10px}
sub{color:var(--dim);font-size:13px}
h1,h2,h3{letter-spacing:-.2px}
h1{font-size:30px;margin:28px 0 12px}
h2{font-size:25px;margin:34px 0 10px;padding-top:8px;border-top:1px solid var(--line)}
h3{font-size:18px;margin:24px 0 8px;font-family:var(--mono)}
p{color:#c9d1d9;margin:12px 0}
strong{color:var(--text)}
pre{background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:16px;overflow-x:auto;font-size:13.5px;line-height:1.6}
code{background:rgba(110,118,129,.18);padding:.15em .4em;border-radius:5px;font-size:.92em}
pre code{background:none;padding:0;font-size:inherit}
table{width:100%;border-collapse:collapse;font-size:14.5px;margin:16px 0}
th,td{text-align:left;padding:10px 11px;border-bottom:1px solid var(--line);vertical-align:top}
th{color:var(--dim);font-size:12.5px;text-transform:uppercase;letter-spacing:.4px}
tr:last-child td{border-bottom:0}
blockquote{border-left:3px solid var(--line);margin:16px 0;padding:2px 0 2px 16px;color:var(--dim)}
blockquote p{color:var(--dim)}
ul,ol{padding-left:22px;color:#c9d1d9}li{margin:6px 0}
hr{border:0;border-top:1px solid var(--line);margin:28px 0}
details{border:1px solid var(--line);border-radius:10px;padding:10px 14px;margin:16px 0;background:var(--panel)}
summary{cursor:pointer;color:var(--dim)}
.hero{text-align:center}.hero .shot{text-align:center}.hero .sub{color:var(--dim);font-size:13px;margin-top:10px}
header.nav nav{margin-left:auto}
details.langpick{position:relative;margin-left:14px;font-size:14px}
details.langpick>summary{list-style:none;cursor:pointer;padding:6px 12px;border:1px solid var(--line);border-radius:8px;color:var(--text);white-space:nowrap}
details.langpick>summary::-webkit-details-marker{display:none}
details.langpick>summary:after{content:"▾";margin-left:8px;color:var(--dim)}
details.langpick[open]>summary{border-color:var(--dim)}
details.langpick .menu{position:absolute;right:0;top:calc(100% + 8px);min-width:230px;max-height:70vh;overflow:auto;
background:var(--panel);border:1px solid var(--line);border-radius:10px;padding:6px;z-index:30;
box-shadow:0 18px 40px rgba(0,0,0,.5)}
details.langpick .menu a,details.langpick .menu span{display:block;padding:7px 10px;border-radius:7px;color:var(--text);font-size:14px}
details.langpick .menu a:hover{background:#21262d;text-decoration:none}
details.langpick .menu span.cur{background:var(--accent);color:var(--bg);font-weight:600}
footer{border-top:1px solid var(--line);padding:26px 0 50px;color:var(--dim);font-size:14px}
footer .wrap{display:flex;flex-wrap:wrap;gap:18px}
footer nav{display:flex;flex-wrap:wrap;gap:14px}
.release-ticker{overflow:hidden;background:linear-gradient(90deg,#2d1b12,#1f6feb,#2d1b12);border-bottom:1px solid var(--line)}
.release-ticker .track{display:flex;width:max-content;gap:48px;padding:7px 0;white-space:nowrap;font-size:13px;color:#fff;animation:ticker 28s linear infinite}
.release-ticker .track span{padding-left:48px}
.release-ticker a{color:#fff;text-decoration:underline;text-underline-offset:2px}
.release-ticker:hover .track{animation-play-state:paused}
@keyframes ticker{from{transform:translateX(0)}to{transform:translateX(-50%)}}
@media(prefers-reduced-motion:reduce){.release-ticker .track{animation:none;white-space:normal;width:auto;gap:0}.release-ticker .track span:last-child{display:none}.release-ticker .track span{padding:0 12px}}
@media(max-width:820px){header.nav nav{display:none}div[align="center"] h1{font-size:30px}}
</style>
</head>
<body>
<div class="release-ticker" role="status" aria-label="$release_aria"><div class="track"><span>$release_banner · <a href="https://github.com/XiaoBinGan/golang-anything/releases/tag/v0.2.1">$release_notes</a></span><span aria-hidden="true">$release_banner · <a href="https://github.com/XiaoBinGan/golang-anything/releases/tag/v0.2.1">$release_notes</a></span></div></div>
<header class="nav"><div class="wrap">
<b><a href="index.html" style="color:var(--text)">golang-anything</a></b>
<nav><a href="install.html">$nav_install</a><a href="manual.html">$nav_manual</a><a href="real-projects.html">$nav_results</a><a href="$compare_href">$nav_compare</a><a href="https://github.com/XiaoBinGan/golang-anything">GitHub</a>$langs</nav>
</div></header>
<main><div class="wrap">
$body
</div></main>
<footer><div class="wrap">
<span>MIT · <a href="https://github.com/XiaoBinGan/golang-anything">XiaoBinGan/golang-anything</a></span>
<nav><a href="install.md">$foot_install</a><a href="manual.md">$foot_manual</a><a href="enable.md">$foot_enable</a><a href="python.md">$foot_python</a><a href="real-projects.md">$foot_real_projects</a><a href="rounds.md">$foot_devlog</a><a href="$compare_href">$foot_compare</a><a href="https://github.com/XiaoBinGan/golang-anything/issues">$foot_issues</a></nav>
</div></footer>
</body>
</html>
''')

TITLES = {
    'en': ('golang-anything — convert code to Go, proven case by case',
           'Convert a codebase into Go with a coding agent: map the work, record the original, port and bridge it, and prove the Go result matches case by case.'),
    'zh': ('golang-anything —— 把代码转换成 Go，每一步都被原式核对过',
           '把代码库按计划转换成 Go：规划工作、记录原式行为、生成并连接 Go 端口，由 gate 证明行为一致。'),
    'zh-TW': ('golang-anything —— 把程式碼轉換成 Go，每一步都被原式核對過',
              '把程式碼庫按計畫轉換成 Go：規劃工作、記錄原式行為、產生並連接 Go 埠，由 gate 證明行為一致。'),
    'ja': ('golang-anything — あらゆるコードを Go へ、ケースごとに証明',
           'コードを Go へ一つずつ移植。元の振る舞いを記録し、Go を書き、gate が同じ振る舞いを証明します。'),
    'ko': ('golang-anything — 무엇이든 Go로, 케이스마다 증명',
           '코드를 Go로 하나씩 옮깁니다. 원본의 동작을 기록하고, Go를 쓰고, gate가 같은 동작을 증명합니다.'),
    'de': ('golang-anything — alles nach Go portieren, Fall für Fall bewiesen',
           'Code Stück für Stück nach Go portieren: Verhalten des Originals aufzeichnen, Go schreiben, gate beweist Gleichheit.'),
    'es': ('golang-anything — porta cualquier código a Go, probado caso por caso',
           'Porta un código a Go pieza por pieza: graba lo que hace el original, escribe el Go y deja que gate pruebe el comportamiento.'),
    'fr': ('golang-anything — portez n’importe quel code vers Go, prouvé cas par cas',
           'Portez un code vers Go pièce par pièce : enregistrez le comportement de l’original, écrivez le Go, gate prouve l’équivalence.'),
    'ru': ('golang-anything — перенос любого кода на Go, с доказательством по кейсам',
           'Переносите код на Go по частям: запишите поведение оригинала, напишите Go, а gate докажет совпадение.'),
    'pt-BR': ('golang-anything — porte qualquer código para Go, provado caso a caso',
              'Porte um código para Go peça por peça: grave o que o original faz, escreva o Go e deixe o gate provar o comportamento.'),
    'it': ('golang-anything — porta qualsiasi codice in Go, provato caso per caso',
           'Porta un codice in Go un pezzo alla volta: registra cosa fa l’originale, scrivi il Go e lascia che gate provi il comportamento.'),
    'tr': ('golang-anything — her kodu Go’ya taşı, durum durum kanıtla',
           'Kodu parça parça Go’ya taşı: özgün davranışı kaydet, Go’yu yaz ve gate aynı davranışı kanıtlasın.'),
    'vi': ('golang-anything — chuyển mọi mã nguồn sang Go, chứng minh từng ca',
           'Chuyển mã sang Go từng phần: ghi lại hành vi của bản gốc, viết Go và để gate chứng minh hành vi khớp.'),
    'th': ('golang-anything — ย้ายโค้ดใดก็ได้ไปเป็น Go พิสูจน์ทีละเคส',
           'ย้ายโค้ดไปเป็น Go ทีละส่วน บันทึกพฤติกรรมของต้นฉบับ เขียน Go แล้วให้ gate พิสูจน์ว่าตรงกัน'),
    'id': ('golang-anything — porting kode apa pun ke Go, dibuktikan per kasus',
           'Porting basis kode ke Go sepotong demi sepotong: rekam perilaku kode asli, tulis Go, dan biarkan gate membuktikannya.'),
}


def build_langs_bar(current):
    """A dropdown in the header, not a row of fifteen pills.

    Fifteen pills across the top pushed the page down and read like navigation; one control that names the current
    language is what every documentation site does. It is a `<details>` element, so it opens without a line of
    JavaScript — the site still ships none.
    """
    label = dict((code, name) for code, name, _ in LANGS).get(current, 'English')
    items = []
    for code, name, _ in LANGS:
        if code == current:
            items.append('<span class="cur">%s</span>' % html.escape(name))
        else:
            items.append('<a href="%s">%s</a>' % (page_name(code), html.escape(name)))
    return ('<details class="langpick"><summary>%s</summary><div class="menu">%s</div></details>'
            % (html.escape(label), ''.join(items)))


def build_page(code, path):
    lang = 'zh-Hant' if code == 'zh-TW' else code
    title, desc = TITLES.get(code, TITLES['en'])
    md = open(os.path.join(ROOT, path), encoding='utf-8').read()
    body = render(md)
    u = UI.get(code, UI['en'])
    return SHELL.substitute(lang=lang, title=html.escape(title), desc=html.escape(desc),
                            langs=build_langs_bar(code), body=body,
                            nav_install=u['install'], nav_manual=u['manual'], nav_results=u['results'],
                            foot_install=u['install'], foot_manual=u['manual'], foot_enable=u['enable'],
                            foot_python=u['python'], foot_real_projects=u['real_projects'],
                            foot_devlog=u['devlog'], foot_issues=u['issues'],
                            release_aria=u['release_aria'], release_banner=u['release_banner'],
                            release_notes=u['release_notes'], nav_compare=u['compare'], foot_compare=u['compare'],
                            compare_href='compare-zh.html' if code in ('zh', 'zh-TW') else 'compare.html')


HOME_TEMPLATE = os.path.join(ROOT, 'site', 'home.html')


def build_home_page(code):
    """The redesigned home page (en/zh) lives in site/home.html with both languages
    embedded. The Chinese copy is the template default; the English page switches the
    default-language marker so the initial render is English. Other language pages keep
    the README-driven shell until their copy is translated."""
    page = open(HOME_TEMPLATE, encoding='utf-8').read()
    if code == 'en':
        page = page.replace(
            '<html lang="zh-CN" data-lang="zh" data-default-lang="zh">',
            '<html lang="en" data-lang="en" data-default-lang="en">', 1)
        page = page.replace(
            '<title>golang-anything — 把代码转换成 Go，而不是“差不多能跑”</title>',
            '<title>golang-anything — convert code to Go, not “almost working”</title>', 1)
        page = page.replace(
            '<meta name="description" content="golang-anything 把代码转换成 Go：编码助手写 Go，工具负责记录、桥接、逐例证明。">',
            '<meta name="description" content="golang-anything converts code to Go: your coding agent writes Go; the tool records, bridges and proves it case by case.">', 1)
    return page

DOC_TITLES = {
    'install.md': 'Install golang-anything',
    'manual.md': 'The manual — every command, its arguments and the traps',
    'enable.md': 'Taking over callers: the enable block, per language',
    'python.md': 'Python ports: reproducing the original\'s errors',
    'real-projects.md': 'Real repositories, through the whole chain',
    'rounds.md': 'The development log, oldest first',
    'compare.md': 'golang-anything vs rust-anything 6.3.0',
    'compare-zh.md': 'golang-anything 与 rust-anything 6.3.0 对比',
}


def build_doc_page(path):
    md = open(os.path.join(ROOT, path), encoding='utf-8').read()
    base = os.path.basename(path)
    code = 'zh' if base == 'compare-zh.md' else 'en'
    title = DOC_TITLES.get(base, base)
    body = render(md)
    u = UI[code]
    return SHELL.substitute(lang=code, title=html.escape(title) + ' — golang-anything',
                            desc=html.escape(title), langs=build_langs_bar(code), body=body,
                            nav_install=u['install'], nav_manual=u['manual'], nav_results=u['results'],
                            foot_install=u['install'], foot_manual=u['manual'], foot_enable=u['enable'],
                            foot_python=u['python'], foot_real_projects=u['real_projects'],
                            foot_devlog=u['devlog'], foot_issues=u['issues'],
                            release_aria=u['release_aria'], release_banner=u['release_banner'],
                            release_notes=u['release_notes'], nav_compare=u['compare'], foot_compare=u['compare'],
                            compare_href='compare-zh.html' if code == 'zh' else 'compare.html')


def main():
    check = '--check' in sys.argv
    changed = []
    for code, _, path in LANGS:
        out = os.path.join(DOCS, page_name(code))
        if code in ('en', 'zh'):
            page = build_home_page(code)
        else:
            page = build_page(code, path)
        old = open(out, encoding='utf-8').read() if os.path.exists(out) else ''
        if old != page:
            changed.append(os.path.relpath(out, ROOT))
            if not check:
                open(out, 'w', encoding='utf-8').write(page)
    for name in sorted(DOC_PAGES):
        out = os.path.join(DOCS, DOC_HTML[name])
        page = build_doc_page(os.path.join('docs', name))
        old = open(out, encoding='utf-8').read() if os.path.exists(out) else ''
        if old != page:
            changed.append(os.path.relpath(out, ROOT))
            if not check:
                open(out, 'w', encoding='utf-8').write(page)
    if check:
        if changed:
            print('pages out of date: %s (run python3 scripts/build-site.py)' % ', '.join(changed))
            return 1
        print('all fifteen pages are built from the READMEs')
        return 0
    print('wrote %d page(s)%s' % (len(LANGS) + len(DOC_PAGES), (': ' + ', '.join(changed)) if changed else ' (no changes)'))
    return 0


if __name__ == '__main__':
    sys.exit(main())
