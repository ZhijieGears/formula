# extract.py <pages dir> <links.json> <out.json>: the example tables of Microsoft's Excel function reference.
# links.json is written to functions.json beside out.json as the list of Excel's functions and their pages.
#
# links.json maps each function name to its page, as linked from
# https://support.microsoft.com/en-us/excel/excel-functions-alphabetical; the pages dir holds each page saved as
# <last path segment>.html. Every table of a page with a row starting "Formula" is kept, cell texts as shown.
import html, json, os, re, sys

pages, links, out = sys.argv[1], json.load(open(sys.argv[2])), sys.argv[3]
byurl = {}
for name, url in links.items():
    byurl.setdefault(url, []).append(name)
result = []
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
        if any(r and r[0] == 'Formula' for r in rows):
            tables.append(rows)
    if tables:
        result.append({'functions': sorted(names), 'url': url, 'tables': tables})
json.dump(result, open(out, 'w'), ensure_ascii=False, indent=1)
json.dump(dict(sorted(links.items())), open(os.path.join(os.path.dirname(out), 'functions.json'), 'w'), indent=1)
