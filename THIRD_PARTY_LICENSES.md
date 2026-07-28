# Third-Party Software

lvtrans does not link against any third-party library. It has zero Go
module dependencies (Go standard library only). At runtime it invokes the
following external programs as separate subprocesses (not linked):

## FFmpeg / ffprobe

lvtrans requires `ffmpeg` and `ffprobe` to be installed and available on
PATH (or pointed to via `-ffmpeg`/`-ffprobe`). These are invoked as
subprocesses; no FFmpeg source or object code is included in or linked into
the lvtrans binary.

FFmpeg is licensed under the GNU Lesser General Public License (LGPL)
version 2.1 or later, or under the GNU General Public License (GPL)
version 2 or later if built with `--enable-gpl` (which is the case for
builds that include libx264/libx265, used by lvtrans's software-fallback
encode path). See https://ffmpeg.org/legal.html for full license terms and
https://www.gnu.org/licenses/old-licenses/gpl-2.0.html /
https://www.gnu.org/licenses/old-licenses/lgpl-2.1.html for the license
texts. If you redistribute an FFmpeg binary alongside lvtrans, you are
responsible for complying with the license of that specific build
(including offering corresponding source where the GPL/LGPL requires it).

## NVIDIA NVENC / NVDEC

Hardware video encode/decode acceleration is provided by the NVIDIA
NVENC/NVDEC hardware blocks, accessed indirectly through FFmpeg's own
NVENC/NVDEC integration (FFmpeg's `hevc_nvenc`, `h264_nvenc`, and
`-hwaccel cuda` code paths). lvtrans does not link against the NVIDIA
Video Codec SDK directly. Use of NVENC/NVDEC hardware is subject to
NVIDIA's applicable driver and SDK license terms; see
https://docs.nvidia.com/video-technologies/video-codec-sdk/ for details.

## Go standard library

lvtrans is written in Go and uses only its standard library, distributed
under the BSD-style Go license: https://go.dev/LICENSE
