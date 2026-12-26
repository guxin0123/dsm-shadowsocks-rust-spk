#!/usr/bin/env python3
"""Generate the self-use probe icon at the sizes DSM requests."""

from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
SIZES = (16, 24, 32, 48, 64, 72, 256)


def font(size):
    for candidate in (
        "C:/Windows/Fonts/segoeuib.ttf",
        "C:/Windows/Fonts/arialbd.ttf",
        "/usr/share/fonts/truetype/dejavu/DejaVuSans-Bold.ttf",
    ):
        try:
            return ImageFont.truetype(candidate, size)
        except OSError:
            continue
    return ImageFont.load_default()


def generate():
    master = Image.new("RGBA", (1024, 1024), (0, 0, 0, 0))
    draw = ImageDraw.Draw(master)
    draw.rounded_rectangle((32, 32, 992, 992), radius=224, fill="#15334f")
    draw.rounded_rectangle((54, 54, 970, 970), radius=204, outline="#2b8fa7", width=18)
    draw.text((512, 450), "SS", font=font(470), fill="#f0fbff", anchor="mm")
    draw.rounded_rectangle((282, 760, 742, 806), radius=23, fill="#e9824e")

    assets = ROOT / "assets"
    assets.mkdir(parents=True, exist_ok=True)
    master.save(assets / "shadowsocks-rust-probe-icon.png", optimize=True)
    for relative in ("probe/ui/images", "app/ui/images"):
        icon_dir = ROOT / relative
        icon_dir.mkdir(parents=True, exist_ok=True)
        for size in SIZES:
            resized = master.resize((size, size), Image.Resampling.LANCZOS)
            resized.save(icon_dir / ("icon_%d.png" % size), optimize=True)


if __name__ == "__main__":
    generate()
    print("generated icon sizes:", ", ".join(str(size) for size in SIZES))
