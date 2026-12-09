# extract.py <pages dir> <links.json> <out.json>: the data of the example tables of Microsoft's Excel function
# reference: inputs, formulas, printed results and the page's address, without the pages' explanatory text.
# links.json is written to functions.json beside out.json as the list of Excel's functions and their pages
# (tests/sources/microsoft/examples.json, tests/sources/microsoft/functions.json).
#
# links.json maps each function name to its page, as linked from
# https://support.microsoft.com/en-us/excel/excel-functions-alphabetical; the pages dir holds each page saved as
# <last path segment>.html. Every table of a page with a row starting "Formula" is read, cell texts as shown, with
# the table pasted at A1 as the pages say:
#   - cells: the input cells (rows above and between the formula rows) that a formula of the table refers to,
#     directly or through another input cell's formula or a reference written as its text, and in a table using
#     INDIRECT every input of fewer than four words (it builds references from text); the rest (headers, the
#     Description column) are prose;
#   - examples: each formula row's 1-based row, formula and the Result column's value. A value the page follows
#     with an explanation keeps the value; a result that is prose (four words or more after that) is left out
#     with its row, unless the formula's outer function returns text (textFunctions in tests/make/microsoft.go,
#     read from there).
import html, json, os, re, sys

pages, links, out = sys.argv[1], json.load(open(sys.argv[2])), sys.argv[3]

REF = re.compile(r"(?<![A-Za-z0-9_.!\"])(\$?[A-Z]{1,3}\$?\d+(?::\$?[A-Z]{1,3}\$?\d+)?|\$?[A-Z]{1,3}:\$?[A-Z]{1,3}|\$?\d+:\$?\d+)(?![A-Za-z0-9_(])")
VALUE = re.compile(r"^(-|\()?\$?-?[\d,]*\.?\d+(E[+-]?\d+)?%?\)?$|^#[A-Z/0!?]+[!?A]$|^(TRUE|FALSE)$", re.I)


def col(s):
    n = 0
    for ch in s:
        n = n * 26 + ord(ch) - 64
    return n


def name(c):
    s = ''
    while c:
        c, r = divmod(c - 1, 26)
        s = chr(65 + r) + s
    return s


def areas(formula):
    """The rectangles (r1, c1, r2, c2) a formula refers to; text inside string literals is left out."""
    f = re.sub(r'"[^"]*"', '""', formula)
    for m in REF.finditer(f.replace('$', '')):
        a = m.group(0).replace('$', '')
        p = a.split(':')
        if len(p) == 2 and p[0].isalpha():
            yield 1, col(p[0]), 1 << 20, col(p[1])
        elif len(p) == 2 and p[0].isdigit():
            yield int(p[0]), 1, int(p[1]), 1 << 14
        else:
            cells = [re.match(r'([A-Z]+)(\d+)', x).groups() for x in p]
            (c1, r1), (c2, r2) = cells[0], cells[-1]
            yield int(r1), col(c1), int(r2), col(c2)


GO = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..', '..', 'make', 'microsoft.go')).read()
TEXT_FUNCTIONS = set(re.search(r'for _, f := range strings.Fields\(`([^`]*)`\)', GO).group(1).split())


def result(formula, text):
    v, _, rest = text.strip().partition(' ')
    if rest and len(rest.split()) >= 3 and re.search('[a-z]', rest) and VALUE.match(v):
        return v
    t = text.strip()
    top = re.match(r'=\s*(?:_xlfn\.)?([A-Za-z][A-Za-z0-9.]*)\(', formula)
    if len(t.split()) >= 4 and not (top and top.group(1).upper() in TEXT_FUNCTIONS):
        return None
    return t


byurl = {}
for fn, url in links.items():
    byurl.setdefault(url, []).append(fn)
res = []
for url, names in sorted(byurl.items()):
    f = os.path.join(pages, os.path.basename(url) + '.html')
    if not os.path.exists(f):
        continue
    page = open(f, encoding='utf-8').read()
    tables = []
    for tb in re.findall(r'<table.*?</table>', page, re.S):
        rows = []
        for tr in re.findall(r'<tr.*?</tr>', tb, re.S):
            rows.append([re.sub(r'\s+', ' ', html.unescape(re.sub(r'<[^>]+>', ' ', c))).strip()
                         for c in re.findall(r'<t[dh][^>]*>(.*?)</t[dh]>', tr, re.S)])
        if not any(r and r[0] == 'Formula' for r in rows):
            continue
        inputs, examples, rescol = {}, [], -1
        for i, r in enumerate(rows):
            if r and r[0] == 'Formula':
                rescol = max((j for j, h in enumerate(r) if 'Result' in h), default=-1)
                continue
            if rescol >= 0 and r and r[0].startswith('='):
                v = result(r[0], r[rescol]) if rescol < len(r) else ''
                if v:
                    examples.append({'row': i + 1, 'formula': r[0], 'result': v})
                continue
            for j, s in enumerate(r):
                if s.strip():
                    inputs[(i + 1, j + 1)] = s
        if not examples:
            continue
        keep, todo = set(), [e['formula'] for e in examples]
        while todo:
            for r1, c1, r2, c2 in areas(todo.pop()):
                for (r, c), s in inputs.items():
                    if r1 <= r <= r2 and c1 <= c <= c2 and (r, c) not in keep:
                        keep.add((r, c))
                        if s.startswith('=') or REF.fullmatch(s.replace('$', '')):
                            todo.append(s)
        if any('INDIRECT(' in e['formula'].upper() for e in examples):
            # INDIRECT builds references from text ("B"&A5): every input but prose stays (the INDIRECT page,
            # https://support.microsoft.com/en-us/excel/functions/indirect-function).
            keep |= {k for k, s in inputs.items() if len(s.split()) < 4}
        cells = {name(c) + str(r): inputs[(r, c)] for r, c in sorted(keep)}
        tables.append({'cells': cells, 'examples': examples})
    if tables:
        res.append({'functions': sorted(names), 'url': url, 'tables': tables})
json.dump(res, open(out, 'w'), ensure_ascii=False, indent=1)
json.dump(dict(sorted(links.items())), open(os.path.join(os.path.dirname(out), 'functions.json'), 'w'), indent=1)
