"""Runs inside the offline media sandbox. stdin is a single user attachment."""
import base64
import json
import math
import pathlib
import subprocess
import sys

speech = sys.argv[1].startswith("speech-")
mode = sys.argv[1].removeprefix("speech-")
source = pathlib.Path("/tmp/clip")
source.write_bytes(sys.stdin.buffer.read(50 * 1024 * 1024 + 1))
if source.stat().st_size > 50 * 1024 * 1024:
    raise ValueError("video too large")


def run(command, *args):
    return subprocess.check_output([command, "-v", "error", "-protocol_whitelist", "file,pipe",
                                    *args], timeout=18, stderr=subprocess.DEVNULL)


info = json.loads(run("ffprobe", "-show_entries", "format=duration:stream=codec_type,width,height:stream_disposition=attached_pic",
                      "-of", "json", str(source)))
streams = info["streams"]
# A file or quoted video can enter through the audio-only transcription path.
# Album artwork is not a video track.
video_track = next((s for s in streams if s["codec_type"] == "video"
                    and not s.get("disposition", {}).get("attached_pic")), None)
audio_limit = 1200 if mode == "audio" and video_track is None else 600
duration = float(info.get("format", {}).get("duration", 0))
if not duration:
    # Containers written to a non-seekable stream can omit the duration header.
    stamps = run("ffprobe", "-read_intervals", f"%+{audio_limit + 1}", "-show_entries", "packet=pts_time",
                 "-of", "csv=p=0", str(source)).splitlines()
    duration = max((float(ts) for ts in stamps if ts.replace(b".", b"", 1).isdigit()), default=0)
if not math.isfinite(duration) or duration <= 0:
    raise ValueError("unavailable duration")
# MP3/AAC encoders pad the last frame. Keep the hard output limit via -t.
if audio_limit < duration <= audio_limit + 0.125:
    duration = float(audio_limit)
result = {"duration": duration, "audio_limit": audio_limit, "has_audio": any(s["codec_type"] == "audio" for s in streams)}
if mode != "audio":
    video = next(s for s in streams if s["codec_type"] == "video")
    if video["width"] * video["height"] > 4096 * 2160:
        raise ValueError("excessive resolution")
    # fps and tile use a bounded number of cells even for variable-rate video.
    filters = (f"fps=6/{duration}:start_time=0:round=up,"
               "scale=400:320:force_original_aspect_ratio=decrease,"
               "pad=400:320:(ow-iw)/2:(oh-ih)/2,tile=3x2")
    png = run("ffmpeg", "-threads", "1", "-i", str(source), "-an", "-vf", filters,
              "-frames:v", "1", "-threads", "1", "-c:v", "png", "-f", "image2pipe", "pipe:1")
    if not png.startswith(b"\x89PNG"):
        raise ValueError("no frames")
    result["grid"] = base64.b64encode(png).decode()
if mode in ("audio", "video") and result["has_audio"] and duration <= audio_limit:
    try:
        # Only shorten long pauses for local ASR. Keep the original duration for admission.
        # Measure before ASR removes pauses. Discard leading and trailing silence.
        events = pathlib.Path("/tmp/pauses")
        filters = ["silencedetect=noise=-40dB:duration=0.5",
                   "ametadata=mode=print:file=/tmp/pauses"]
        if speech:
            filters.append("silenceremove=start_periods=1:start_duration=0.03:start_threshold=-65dB:"
                       "start_silence=0.15:stop_periods=-1:stop_duration=1.5:stop_threshold=-60dB:"
                       "stop_silence=0.5")

        def encode(chain):
            options = ["-af", ",".join(chain)] if chain else []
            return run("ffmpeg", "-threads", "1", "-t", str(audio_limit), "-i", str(source), "-vn",
                       *options, "-ac", "1", "-ar", "24000", "-b:a", "64k", "-f", "mp3", "pipe:1")

        try:
            mp3 = encode(filters)
        except subprocess.CalledProcessError:
            # Some minimal builds omit metadata filters. Audio is still usable.
            mp3 = encode(filters[2:])
        else:
            if events.exists():
                pauses = []
                start = None
                for line in events.read_text().splitlines():
                    key, _, value = line.partition("=")
                    if key == "lavfi.silence_start":
                        start = float(value)
                    if key == "lavfi.silence_end" and start is not None:
                        end = float(value)
                        if 0.05 < start < end < duration - 0.05:
                            pauses.append(end - start)
                        start = None
                result["pause_count"] = len(pauses)
                result["pause_seconds"] = round(sum(pauses), 2)
                result["max_pause"] = round(max(pauses, default=0), 2)
        if 0 < len(mp3) <= audio_limit * 8000 + 4096:
            result["audio"] = base64.b64encode(mp3).decode()
    except subprocess.SubprocessError:
        if mode == "audio":
            raise
json.dump(result, sys.stdout)
