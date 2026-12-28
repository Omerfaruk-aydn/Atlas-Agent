# Offline calibrated stereo reconstruction

`atlas_photogrammetry.py` reconstructs dense colored surface patches on CPU from **local, undistorted photos with known camera intrinsics**. Camera poses may be supplied, or estimated for exactly two views using a known physical baseline. It performs pairwise rectification and OpenCV StereoSGBM, back-projects valid disparities into world coordinates, and triangulates only short edges. It does not estimate intrinsics or perform a 360-degree scan: adjacent pairs must be ordered left to right, have overlapping views and positive disparity. The output is a collection of stereo patches, not a fused, watertight mesh. Occluded, reflective, textureless or thin surfaces can be missing or inaccurate. Camera translation determines scale; without metric calibration dimensions are not metric. Review and clean geometry before production use.

Use Python 3.11 with NumPy, SciPy and OpenCV (`opencv-python`); Blender 4.3 is optional for `.blend` and `.glb`. Install dependencies in a temporary virtual environment, for example `python -m venv TEMP_ENV`, then `TEMP_ENV/bin/python -m pip install numpy scipy opencv-python` (on Windows use `TEMP_ENV\Scripts\python.exe`). No data is uploaded. Keep the output directory outside the image directory; existing output is refused.

Camera JSON example, with world-to-camera `x_cam = R * x_world + t`, in OpenCV axes (X right, Y down, Z forward), translations in metres. All images must have identical dimensions and the same undistorted pinhole intrinsics. `file` must be a filename in the photo directory; add further adjacent views as needed.

```json
{"intrinsics": [[622.22,0,320],[0,622.22,240],[0,0,1]], "views": [
  {"file":"left.png", "rotation":[[1,0,0],[0,1,0],[0,0,1]], "translation":[0,0,0]},
  {"file":"right.png", "rotation":[[1,0,0],[0,1,0],[0,0,1]], "translation":[-0.36,0,0]}
]}
```

```sh
python atlas_photogrammetry.py --images photos --cameras cameras.json --out result \
  --min-depth 0.5 --max-depth 10 --disparities 128 --stride 2 \
  --max-edge 0.15 --blender /path/to/blender
```

Disparity range must be a positive multiple of 16; increase it to cover `focal_length_pixels * baseline_metres / nearest_depth_metres`, while keeping it below image width. Use calibrated, fixed-exposure photos with sufficient textured overlap and consistent lighting. `max-edge` in metres rejects bridging triangles over depth discontinuities. `report.json` reports each baseline, disparity coverage and median, vertex and face counts, and bounds. It does not certify accuracy; validate against known dimensions and examine the mesh.

The Blender option imports vertex-colored PLY and writes `reconstruction.blend` and `reconstruction.glb`. Without it the PLY and report remain usable in other tools. Input files are read only. Failures return a nonzero status; a Blender import failure may leave the PLY and report for inspection.

To repeat the actual render-and-reconstruct test, set `ATLAS_TEST_BLENDER` to the Blender executable and run `python -m unittest discover -s <assets-directory> -p test_photogrammetry.py -v`. It renders three textured views, checks depth against known ground-truth geometry, verifies output and input hashes, and tests unsafe output rejection. These views are synthetic and calibrated; they do not establish performance on real-world handheld photography.

## Estimating a two-view pose

Provide the same intrinsics and two filenames in the JSON; omit rotation and translation. Add `--infer-pose --baseline 0.36` to specify the measured camera separation in metres. ORB feature matches, a RANSAC essential matrix and cheirality recover the relative pose; the command rejects insufficient matches, weak inlier support or median parallax below 0.5 degrees. Output coordinates are in the first camera's OpenCV coordinate system, with its origin at the camera, and scale comes from the baseline. Image pair order must produce positive horizontal disparity after rectification. Two-view inference avoids overlapping multi-pair patches; it does not infer unknown intrinsics or validate real-world metric accuracy. Low texture, repeated patterns, pure rotation and near-planar scenes can yield unreliable or rejected pose estimates. Check geometry against measured references.

## Multi-view fusion

For three or more views with known poses, add `--fuse --fusion-radius 0.04 --max-points 500000`. Each adjacent stereo pair is transformed to world space. A point survives when a different pair has a neighbor within the radius; surviving points are voxel-averaged with their colors, faces are remapped, and duplicate or degenerate faces are removed. The report records counts, average supporting pairs and color samples. Candidates must also agree with another pair’s rectified depth map within the radius; behind-surface, out-of-frame and unavailable-depth projections are reported separately. These are confidence indicators, not calibrated uncertainty; occlusions and similarly incorrect measurements can still pass. Fine details below the voxel radius may disappear and incomplete overlap is discarded. `--max-depth-mib` bounds retained depth maps and `--max-points` bounds accumulated points; neither bounds image decoding, stereo buffers or all memory; use appropriately sized images. The result may have holes and is not watertight.
