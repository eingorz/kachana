#!/bin/sh
# Recreates the samples. All content is synthetic, the coordinates are made up.
set -eu
cd "$(dirname "$0")"
V="-f lavfi -i testsrc=size=96x64:rate=10:duration=0.6"
A="-f lavfi -i sine=frequency=440:duration=0.6:sample_rate=44100"
ff() { ffmpeg -v error -y "$@"; }
LOC="-metadata location=+12.3456+065.4321/ -metadata com.apple.quicktime.location.ISO6709=+12.3456+065.4321/ -metadata title=secret-title"
H264="-c:v libx264 -preset veryslow -pix_fmt yuv420p"
AAC="-c:a aac -b:a 24k"
ff $V $A $H264 $AAC $LOC h264_aac.mp4
ff $V $A $H264 $AAC $LOC -movflags use_metadata_tags h264_aac_keys.mp4
ff $V $A $H264 $AAC $LOC -f mov h264_aac.mov
ff $V $A -c:v libx265 -x265-params log-level=error -tag:v hvc1 -pix_fmt yuv420p $AAC hevc.mp4
ff $V $A -c:v libvpx-vp9 -pix_fmt yuv420p -b:v 20k -c:a libopus -b:a 12k $LOC vp9_opus.webm
ff $V $A -c:v libvpx -pix_fmt yuv420p -b:v 20k -c:a libvorbis $LOC vp8_vorbis.webm
