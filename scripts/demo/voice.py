"""Free-voice draft of the voiceover with Piper: one wav per transcript section in demo-out/voice/.
Run with the Piper venv: /tmp/piper-venv/bin/python scripts/demo/voice.py"""
import json, re, subprocess, sys, wave, pathlib
ROOT = pathlib.Path(__file__).resolve().parents[2]
VOICE = "/tmp/piper-voices/en_US-ryan-high.onnx"
text = (ROOT / "docs/deliverables/voiceover-transcript.md").read_text()
parts = re.split(r"^## ", text, flags=re.M)[1:]
out = ROOT / "demo-out/voice"; out.mkdir(parents=True, exist_ok=True)
durs = {}
for i, part in enumerate(parts):
    title, body = part.split("\n", 1)
    body = " ".join(body.split())
    f = out / f"{i:02d}.wav"
    subprocess.run([sys.executable, "-m", "piper", "-m", VOICE, "-f", str(f), "--length-scale", "1.0"], input=body.encode(), check=True, capture_output=True)
    with wave.open(str(f)) as w: durs[i] = round(w.getnframes() / w.getframerate(), 2)
    print(i, title, durs[i])
(out / "durations.json").write_text(json.dumps(durs))
