"""Saca de los fixtures de Miranda Bosch los datos de contacto y la dirección exacta."""
import gzip, json, re, sys

def scrub(o):
    if isinstance(o, list):
        return [scrub(x) for x in o]
    if isinstance(o, dict):
        o = {k: scrub(v) for k, v in o.items() if k not in ("broker", "real_estate", "floor_number", "apartment_number")}
        if "rounded_address" in o and "address" in o:
            o["address"] = o["rounded_address"]
        return o
    return o

for path in sys.argv[1:]:
    raw = gzip.open(path, "rb").read().decode("utf-8")
    if path.endswith(".json.gz"):
        out = json.dumps(scrub(json.loads(raw)), ensure_ascii=False, separators=(",", ":"))
    else:
        m = re.search(r'(<script id="__NEXT_DATA__"[^>]*>)(.*?)(</script>)', raw, re.S)
        data = json.loads(m.group(2))
        broker = data["props"]["pageProps"]["propertyData"].get("broker", {})
        exact = data["props"]["pageProps"]["propertyData"].get("address", "")
        data = scrub(data)
        out = raw[:m.start(2)] + json.dumps(data, ensure_ascii=False, separators=(",", ":")).replace("</", "<\\/") + raw[m.end(2):]
        for name in filter(None, [broker.get("fullname"), broker.get("first_name"), broker.get("last_name"), broker.get("email"), exact]):
            out = out.replace(name, "")
        out = re.sub(r"wa\.me/\d+", "wa.me/0", out)
        out = re.sub(r"(phone=|tel:\+?)[\d ]+", r"\g<1>0", out)
        out = re.sub(r"[A-Za-z0-9._-]+@mirandabosch\.com", "", out)
    with gzip.GzipFile(path, "wb", compresslevel=9, mtime=0) as f:
        f.write(out.encode("utf-8"))
    print(path, len(raw), "->", len(out))
