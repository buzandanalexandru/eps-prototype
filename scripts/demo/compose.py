"""Composes the recorded clips (demo-out/raw/*.webm) into one MP4 per scene and the rough cut, with
ffmpeg: phones framed on a dark background, split screens aligned by wall-clock time, speed-ups
labelled, title and end cards. Then mixes the Piper draft voice (demo-out/voice/) at the scene starts.
Run: python3 scripts/demo/compose.py"""
import json, pathlib, subprocess, tempfile, wave

ROOT = pathlib.Path(__file__).resolve().parents[2]
RAW, OUT = ROOT / "demo-out/raw", ROOT / "demo-out"
SEG = OUT / "segments"; SEG.mkdir(parents=True, exist_ok=True)
FONT = "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
BOLD = "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf"
BG = "0x14161c"
TMP = pathlib.Path(tempfile.mkdtemp())
M = {p.stem: json.loads(p.read_text()) for p in RAW.glob("*.json")}

def run(cmd):
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode: raise SystemExit(" ".join(map(str, cmd))[:500] + "\n" + r.stderr[-2000:])

def dur(f):
    return float(subprocess.run(["ffprobe", "-v", "error", "-show_entries", "format=duration", "-of", "csv=p=0", str(f)], capture_output=True, text=True).stdout)

_n = [0]
def txt(s):
    _n[0] += 1; f = TMP / f"t{_n[0]}.txt"; f.write_text(s); return str(f)

def text_filter(t, x, y, size=34, bold=False, color="white", box=True):
    f = f"drawtext=fontfile={BOLD if bold else FONT}:textfile={txt(t)}:x={x}:y={y}:fontsize={size}:fontcolor={color}"
    if box: f += ":box=1:boxcolor=black@0.6:boxborderw=14"
    return f

def segment(name, length, layers, texts=()):
    """layers: dicts(src, ss, speed, x, y, w|h, delay). texts: (text, x, y, size, bold)."""
    cmd = ["ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", f"color=c={BG}:s=1920x1080:r=30:d={length}"]
    fc, last = [], "0:v"
    for i, L in enumerate(layers, 1):
        sp = L.get("speed", 1)
        cmd += ["-ss", str(max(0, L["ss"])), "-t", str(length * sp + 2), "-i", str(RAW / f"{L['src']}.webm")]
        size = f"scale={L['w']}:-2" if "w" in L else f"scale=-2:{L['h']}"
        ch = f"[{i}:v]setpts=(PTS-STARTPTS)/{sp},fps=30,{size}:flags=lanczos"
        if L.get("delay"): ch += f",tpad=start_duration={L['delay']}:color={BG}"
        ch += f",tpad=stop_mode=clone:stop_duration={length}[l{i}]"
        fc.append(ch)
        fc.append(f"[{last}][l{i}]overlay={L['x']}:{L['y']}:shortest=0[o{i}]"); last = f"o{i}"
    chain = ",".join(text_filter(*t) for t in texts) or "null"
    fc.append(f"[{last}]{chain},format=yuv420p[v]")
    out = SEG / f"{name}.mp4"
    run(cmd + ["-filter_complex", ";".join(fc), "-map", "[v]", "-t", str(length), "-r", "30", "-c:v", "libx264", "-preset", "veryfast", "-crf", "20", str(out)])
    return out

def card(name, length, lines):
    return segment(name, length, [], [(t, "(w-text_w)/2", y, s, b, "white", False) for t, y, s, b in lines])

PH = dict(h=1000, x=666, y=40)              # one phone, centred
DESK = dict(w=1920, x=0, y=0)               # desktop, full frame
def split_desk_phone(d, p):                  # desktop left, phone right
    return [dict(d, w=1300, x=30, y=200), dict(p, h=900, x=1360, y=110)]
def label(t, x, y=150, size=30): return (t, x, y, size, True)
def cap(t): return (t, 40, 1000, 32, False)

scenes = {}  # scene -> list of segment files
S = lambda k, *f: scenes.setdefault(k, []).extend(f)

# Hook (title card, then the NIBIRU sample shop on a phone).
S("00-hook", card("00a-title", 5, [("EPS", 330, 120, True), ("ticketing for every organiser", 500, 54, False),
                                   ("Live prototype · sample data labelled · simulated payments only", 640, 30, False)]))
h = M["hook"]
S("00-hook", segment("00b-hook", 14, [dict(src="hook", ss=h["start"], speed=0.8, **PH)],
                      [label("NIBIRU (organiser #1) on EPS · phone, Romanian", 40, 60)]))

# Act 1.
a = M["act1"]
S("01-act1",
  segment("01a-brief", 8, [dict(src="act1", ss=a["start"], speed=(a["run"] + 3 - a["start"]) / 8, **DESK)],
          [cap("Act 1 · a new organiser (sample) writes one sentence to the AI copilot")]),
  segment("01b-draft", 20, [dict(src="act1", ss=a["result"] - 1, speed=(a["end"] - a["result"] + 1) / 20, **DESK)],
          [cap(f"AI run trimmed: it took {a['result'] - a['run']:.0f} s · draft only, a person publishes")]),
  segment("01c-shop", 10, [dict(src="act1-shop", ss=M["act1-shop"]["start"], speed=1, **PH)],
          [label("The published shop on a phone, in Romanian", 40, 60)]))

# Act 2.
a2, q = M["act2"], M["act2-queue"]
S("02-act2",
  segment("02a-settings", 7, [dict(src="act2", ss=a2["start"], speed=(a2["started"] - a2["start"]) / 7, **DESK)],
          [cap("Act 2 · rehearsal on production: 1,000 simulated fans, 10% bots, provider A down 45 s")]))
L = a2["dashboard"]; dashlen = (a2["truth"] + 4 - L) / 4
# The phone: a fan on Promenada's real sale goes through the waiting room, is let in and pays at the
# simulated provider (act2-buy), sped up to fill the dashboard segment.
b = M["act2-buy"]; bsp = max(1.0, (b["end"] - b["start"]) / dashlen)  # real time when it fits; the last frame (the paid ticket) holds
S("02-act2", segment("02b-run", dashlen, split_desk_phone(dict(src="act2", ss=L, speed=4), dict(src="act2-buy", ss=b["start"], speed=bsp)),
          [label("Live dashboard · simulated run · 4x speed", 30), label("A fan: queue → paid" + (f" · {bsp:.1f}x" if bsp > 1 else " · real time"), 1300, 60)]))
ps, pf = M["promoter-studio"], M["promoter-fan"]
off = pf["t0"] - ps["t0"]; ln = (pf["end"] - pf["start"]) / 1.5
S("02-act2", segment("02c-promoter", ln, split_desk_phone(dict(src="promoter-studio", ss=pf["start"] + off, speed=1.5), dict(src="promoter-fan", ss=pf["start"], speed=1.5)),
          [label("Organiser: promoter leaderboard · 1.5x", 30), label("Fan: link + code ANA10", 1360, 60), cap("Simulated payment provider; Galaxia is sample data")]))

# Act 3.
c = M["concierge"]
S("03-act3", segment("03a-concierge", (c["end"] - c["start"]) / 1.6, [dict(src="concierge", ss=c["start"], speed=1.6, **PH)],
          [label("Act 3 · AI concierge (RO) · 1.6x", 40, 60)]))
sl, f1, f2 = M["squad-leader"], M["squad-friend1"], M["squad-friend2"]
S("03-act3", segment("03b-squad-leader", (sl["board"] - sl["start"]) / 2, [dict(src="squad-leader", ss=sl["start"], speed=2, **PH)],
          [label("Squad buy · the leader pays their share · 2x", 40, 60)]))
o1, o2 = f1["t0"] - sl["t0"], f2["t0"] - sl["t0"]
start = o1 + f1["start"]; ln = (sl["end"] - start) / 2.5
S("03-act3", segment("03c-squad-friends", ln, [
    dict(src="squad-leader", ss=start, speed=2.5, h=900, x=96, y=120),
    dict(src="squad-friend1", ss=f1["start"], speed=2.5, h=900, x=696, y=120),
    dict(src="squad-friend2", ss=0, speed=2.5, h=900, x=1296, y=120, delay=round((o2 - start) / 2.5, 2))],
    [label("Leader", 96, 60), label("Friend 1 (RO)", 696, 60), label("Friend 2", 1296, 60), ("2.5x speed", 1660, 60, 26, False)]))
rs, rb, d = M["resale-seller"], M["resale-buyer"], M["door"]
S("03-act3",
  segment("03d-seller", (rs["listed"] - rs["start"]) / 1.3, [dict(src="resale-seller", ss=rs["start"], speed=1.3, **PH)],
          [label("Rotating code · resale at face value · 1.3x", 40, 60), label("Sample event", 40, 110, 26)]),
  segment("03e-buyer", (rb["newcode"] + 2 - rb["start"]) / 1.5, [dict(src="resale-buyer", ss=rb["start"], speed=1.5, **PH)],
          [label("Another fan buys it (RO) · 1.5x", 40, 60)]),
  segment("03f-door", (d["end"] - d["start"]) / 1.6, split_desk_phone(dict(src="door", ss=d["start"], speed=1.6), dict(src="resale-buyer", ss=rb["newcode"] - 0.5, speed=0.05)),
          [label("Door: seller's old code, then the buyer's new code", 30), label("Buyer's ticket", 1360, 60)]))

# Breadth.
def tail(name, src, secs, speed=1, phone=True, title=""):
    m = M[src]; ss = max(m["start"], m["end"] - secs * speed)
    return segment(name, secs, [dict(src=src, ss=ss, speed=speed, **(PH if phone else DESK))], [label(title, 40, 60)] if phone else [cap(title)])
S("04-breadth",
  tail("04a-upgrade", "b-upgrade", 7, 1, True, "Upgrade GA to VIP: pay the difference"),
  tail("04b-partner", "b-partner", 9, 1.2, True, "Partner VIP shop: access code, same capacity"),
  tail("04c-webhooks", "b-webhooks", 5, 1, False, "Signed webhooks to the organiser's own systems"),
  tail("04d-marketplace", "b-marketplace", 5, 1, False, "Marketplace across organisers (sample data labelled)"),
  segment("04e-mcp", 15, [dict(src="b-mcp", ss=M["b-mcp"]["start"], speed=(M["b-mcp"]["end"] - M["b-mcp"]["start"]) / 15, **DESK)],
          [cap("An AI assistant over MCP: search, details, cart link into the organiser's shop")]))

# Scale and close.
s = M["scale"]
S("05-scale", segment("05a-scale", 37, [dict(src="scale", ss=s["start"], speed=(s["end"] - s["start"]) / 37, **DESK)],
          [cap("/scale · Measured on one pod · Simulated in production · Calculated to 100,000")]))
S("06-close",
  card("06a-arch", 6, [("How it's built (all in the EU)", 200, 56, True),
                       ("Next.js control plane on Vercel (Frankfurt)  ·  Postgres on Neon (Frankfurt)", 380, 34, False),
                       ("Go data plane on Kubernetes (DigitalOcean, Amsterdam)  ·  Redis in the cluster", 450, 34, False),
                       ("AI drafts only: a person publishes, buys and sends", 560, 34, False),
                       ("Two simulated payment providers with failover  ·  no real payments", 630, 34, False)]),
  card("06b-end", 6, [("EPS", 330, 120, True), ("open to every organiser, fair to every fan", 500, 50, False),
                      ("eps-prototype.vercel.app", 620, 40, False)]))

# One MP4 per scene, then the rough cut.
def concat(files, out):
    lst = TMP / (out.stem + ".txt"); lst.write_text("".join(f"file '{f}'\n" for f in files))
    run(["ffmpeg", "-v", "error", "-y", "-f", "concat", "-safe", "0", "-i", str(lst), "-c", "copy", str(out)])
starts, t, timeline = {}, 0.0, []
for k in sorted(scenes):
    out = OUT / f"scene-{k}.mp4"; concat(scenes[k], out)
    starts[k] = t; timeline.append(f"{int(t // 60)}:{t % 60:04.1f}  {k}  ({dur(out):.1f} s)"); t += dur(out)
concat([OUT / f"scene-{k}.mp4" for k in sorted(scenes)], OUT / "rough-cut.mp4")
total = dur(OUT / "rough-cut.mp4")
timeline.append(f"total {int(total // 60)}:{total % 60:04.1f}")
(OUT / "timeline.txt").write_text("\n".join(timeline) + "\n")
print("\n".join(timeline))

# Draft voice: section i of the transcript starts at scene i (the close follows the scale scene).
V = OUT / "voice"
if (V / "00.wav").exists():
    keys = sorted(scenes)
    inputs, fc = [], []
    for i in range(len(keys)):
        w = V / f"{i:02d}.wav"
        if not w.exists(): continue
        at = starts[keys[i]] + (0.5 if i else 0.8)
        inputs += ["-i", str(w)]; fc.append(f"[{len(inputs) // 2 - 1}:a]adelay={int(at * 1000)}|{int(at * 1000)}[a{i}]")
    n = len(inputs) // 2
    fc.append("".join(f"[a{i}]" for i in range(n)) + f"amix=inputs={n}:normalize=0,apad=whole_dur={total}[a]")
    run(["ffmpeg", "-v", "error", "-y", *inputs, "-filter_complex", ";".join(fc), "-map", "[a]", "-t", str(total), "-ac", "1", "-ar", "44100", "-b:a", "128k", str(OUT / "voiceover-draft.mp3")])
    run(["ffmpeg", "-v", "error", "-y", "-i", str(OUT / "rough-cut.mp4"), "-i", str(OUT / "voiceover-draft.mp3"), "-c:v", "copy", "-c:a", "aac", "-b:a", "128k", "-shortest", str(OUT / "rough-cut-with-draft-voice.mp4")])
    print("voice mixed")
