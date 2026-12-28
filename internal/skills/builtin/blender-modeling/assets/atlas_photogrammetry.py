#!/usr/bin/env python3
"""Offline calibrated multi-view stereo to PLY and optionally Blender.

Camera JSON uses OpenCV world-to-camera coordinates, metre translations and
one shared intrinsic matrix. No camera calibration or scale recovery is done.
"""
import argparse
import json
import math
from pathlib import Path
import subprocess
import sys

import cv2
import numpy as np
from scipy.spatial import cKDTree


def fail(message):
    raise ValueError(message)


def infer_stereo_pose(left, right, k, baseline):
    if not math.isfinite(baseline) or baseline <= 0:
        fail('A positive finite metric baseline is required')
    orb = cv2.ORB_create(nfeatures=10000, fastThreshold=8)
    kp1, desc1 = orb.detectAndCompute(cv2.cvtColor(left, cv2.COLOR_BGR2GRAY), None)
    kp2, desc2 = orb.detectAndCompute(cv2.cvtColor(right, cv2.COLOR_BGR2GRAY), None)
    if desc1 is None or desc2 is None:
        fail('Insufficient feature matches for pose estimation')
    matches = cv2.BFMatcher(cv2.NORM_HAMMING).knnMatch(desc1, desc2, k=2)
    good = [m for pair in matches if len(pair) == 2 for m,n in [pair] if m.distance < .75*n.distance]
    if len(good) < 40:
        fail('Insufficient feature matches for pose estimation')
    a = np.float64([kp1[m.queryIdx].pt for m in good]); b = np.float64([kp2[m.trainIdx].pt for m in good])
    e, mask = cv2.findEssentialMat(a, b, k, method=cv2.RANSAC, prob=.999, threshold=1.0)
    if e is None or e.shape != (3,3) or mask is None:
        fail('Essential matrix estimation failed')
    inliers = int(mask.sum())
    if inliers < 30 or inliers / len(good) < .4:
        fail('Insufficient essential-matrix inliers')
    count, rotation, translation, pose_mask = cv2.recoverPose(e, a, b, k, mask=mask.copy())
    if count < 25 or count / inliers < .6:
        fail('Insufficient cheirality-confirmed matches')
    chosen = pose_mask.reshape(-1) != 0
    rays1 = cv2.undistortPoints(a[chosen].reshape(-1,1,2), k, None).reshape(-1,2)
    rays2 = cv2.undistortPoints(b[chosen].reshape(-1,1,2), k, None).reshape(-1,2)
    v1 = np.column_stack((rays1, np.ones(len(rays1)))) @ rotation.T
    v2 = np.column_stack((rays2, np.ones(len(rays2))))
    cosines = np.sum(v1*v2,axis=1)/(np.linalg.norm(v1,axis=1)*np.linalg.norm(v2,axis=1))
    parallax = float(np.degrees(np.median(np.arccos(np.clip(cosines,-1,1)))))
    if not math.isfinite(parallax) or parallax < .5:
        fail('Insufficient parallax for reliable reconstruction')
    return rotation, translation.reshape(3)*baseline, {'matches':len(good),'essential_inliers':inliers,'cheirality_inliers':int(count),'median_parallax_degrees':parallax}


def reprojection_check(points, depth, rotation, translation, rectification, projection, tolerance):
    """Classify points against a rectified camera depth map in metres."""
    camera = (points @ rotation.T + translation) @ rectification.T
    z = camera[:, 2]
    uvw = camera @ projection[:3,:3].T
    with np.errstate(divide='ignore', invalid='ignore'):
        uv = np.rint(uvw[:,:2] / uvw[:,2,None])
    h,w = depth.shape
    inside = (z > 0) & np.isfinite(uv).all(axis=1) & (uv[:,0]>=0) & (uv[:,0]<w) & (uv[:,1]>=0) & (uv[:,1]<h)
    measured = np.full(len(points),np.nan)
    xy = uv[inside].astype(np.int64)
    measured[inside] = depth[xy[:,1],xy[:,0]]
    observed = inside & np.isfinite(measured) & (measured > 0)
    delta = z - measured
    consistent = observed & (np.abs(delta) <= tolerance)
    occluded = observed & (delta > tolerance)
    conflict = observed & (delta < -tolerance)
    return consistent, occluded, conflict, ~inside, inside & ~observed, delta


def reconstruct(images, calibration, output, *, max_depth, min_depth=0.1,
                disparities=128, block_size=5, stride=2, max_edge=0.15, infer_pose=False, baseline=None, fuse=False, fusion_radius=.06, max_points=500000, max_depth_mib=256):
    images = Path(images).resolve(strict=True)
    calibration = Path(calibration).resolve(strict=True)
    output = Path(output).resolve()
    if not images.is_dir() or output == images or images in output.parents:
        fail('Output must be outside the input image directory')
    if output.exists():
        fail('Output already exists')
    if not (0 < min_depth < max_depth and disparities >= 16 and disparities % 16 == 0
            and block_size >= 3 and block_size % 2 and stride >= 1 and max_edge > 0):
        fail('Invalid stereo parameters')
    cfg = json.loads(calibration.read_text(encoding='utf-8'))
    k = np.asarray(cfg['intrinsics'], dtype=np.float64)
    views = cfg['views']
    if k.shape != (3, 3) or not np.isfinite(k).all() or k[0, 0] <= 0 or k[1, 1] <= 0 or len(views) < 2:
        fail('Invalid intrinsics or fewer than two views')
    if infer_pose and len(views) != 2:
        fail('Pose inference requires exactly two views')
    if infer_pose and (baseline is None or not math.isfinite(baseline) or baseline <= 0):
        fail('Pose inference requires a positive baseline')
    loaded = []
    for view in views:
        name = view['file']
        if Path(name).name != name:
            fail('View filenames must be local filenames')
        path = (images / name).resolve(strict=True)
        if path.parent != images:
            fail('View escapes image directory')
        image = cv2.imdecode(np.fromfile(path, dtype=np.uint8), cv2.IMREAD_COLOR)
        r = np.asarray(view.get('rotation', np.eye(3) if infer_pose else []), dtype=np.float64)
        t = np.asarray(view.get('translation', [0,0,0] if infer_pose else []), dtype=np.float64).reshape(-1)
        if image is None or r.shape != (3, 3) or t.shape != (3,) or not np.isfinite(r).all() or not np.isfinite(t).all() or not np.allclose(r @ r.T, np.eye(3), atol=1e-4) or not np.isclose(np.linalg.det(r), 1, atol=1e-4):
            fail(f'Invalid image or pose: {name}')
        if loaded and image.shape != loaded[0][0].shape:
            fail('All images must have the same dimensions')
        loaded.append((image, r, t))
    pose_info = None
    if infer_pose:
        r, t, pose_info = infer_stereo_pose(loaded[0][0], loaded[1][0], k, baseline)
        loaded[0] = (loaded[0][0], np.eye(3), np.zeros(3))
        loaded[1] = (loaded[1][0], r, t)
    h, w = loaded[0][0].shape[:2]
    if fuse and (max_depth_mib <= 0 or (len(views)-1)*h*w*4 > max_depth_mib*1024*1024):
        fail('Depth-map memory budget exceeded')
    if w <= disparities + block_size or h < block_size:
        fail('Images are too small for disparity range')
    if fuse and (len(views) < 3 or infer_pose or fusion_radius <= 0):
        fail('Fusion requires at least three known-pose views and a positive radius')
    vertices, colors, faces, pairs, pair_ranges, depth_maps = [], [], [], [], [], []
    stereo = cv2.StereoSGBM_create(minDisparity=0, numDisparities=disparities,
        blockSize=block_size, P1=8*block_size**2, P2=32*block_size**2,
        disp12MaxDiff=1, uniquenessRatio=10, speckleWindowSize=80,
        speckleRange=2, mode=cv2.STEREO_SGBM_MODE_SGBM_3WAY)
    for index in range(len(loaded)-1):
        left, r1, t1 = loaded[index]; right, r2, t2 = loaded[index+1]
        relative_r = r2 @ r1.T
        relative_t = t2 - relative_r @ t1
        baseline = float(np.linalg.norm(relative_t))
        if baseline < 1e-5:
            fail(f'Pair {index} has zero baseline')
        rr1, rr2, p1, p2, q, _, _ = cv2.stereoRectify(k, np.zeros(5), k, np.zeros(5), (w,h), relative_r, relative_t.reshape(3,1), flags=cv2.CALIB_ZERO_DISPARITY, alpha=0)
        if p2[0,3] >= 0:
            fail(f'Pair {index} must be ordered left-to-right in camera coordinates')
        m1 = cv2.initUndistortRectifyMap(k,None,rr1,p1,(w,h),cv2.CV_32FC1)
        m2 = cv2.initUndistortRectifyMap(k,None,rr2,p2,(w,h),cv2.CV_32FC1)
        rect1 = cv2.remap(left,*m1,cv2.INTER_LINEAR); rect2 = cv2.remap(right,*m2,cv2.INTER_LINEAR)
        disparity = stereo.compute(cv2.cvtColor(rect1,cv2.COLOR_BGR2GRAY),cv2.cvtColor(rect2,cv2.COLOR_BGR2GRAY)).astype(np.float32)/16
        xyz = cv2.reprojectImageTo3D(disparity,q)
        valid = (disparity > 0) & np.isfinite(xyz).all(axis=2) & (xyz[:,:,2] >= min_depth) & (xyz[:,:,2] <= max_depth)
        if fuse:
            depth_maps.append((np.where(valid, xyz[:,:,2], np.nan),r1,t1,rr1,p1))
        sampled = xyz[::stride,::stride]; mask = valid[::stride,::stride]
        safe = np.where(mask[:,:,None], sampled, 0)
        world = ((safe.reshape(-1,3) @ rr1) - t1) @ r1
        indices = np.full(mask.shape,-1,dtype=np.int64); indices[mask] = np.arange(len(vertices),len(vertices)+int(mask.sum()))
        points = world.reshape(*mask.shape,3); rgb = cv2.cvtColor(rect1,cv2.COLOR_BGR2RGB)[::stride,::stride]
        start = len(vertices)
        if start + int(mask.sum()) > max_points:
            fail('Point budget exceeded')
        vertices.extend(points[mask].tolist()); colors.extend(rgb[mask].tolist())
        pair_ranges.append((start,len(vertices)))
        for y in range(mask.shape[0]-1):
            for x in range(mask.shape[1]-1):
                for tri in (((y,x),(y,x+1),(y+1,x)),((y+1,x),(y,x+1),(y+1,x+1))):
                    if all(mask[a,b] for a,b in tri):
                        pts = [points[a,b] for a,b in tri]
                        if max(np.linalg.norm(pts[a]-pts[b]) for a,b in ((0,1),(1,2),(2,0))) <= max_edge:
                            faces.append([int(indices[a,b]) for a,b in tri])
        pairs.append({'left':views[index]['file'],'right':views[index+1]['file'],'baseline_m':baseline,'valid_pixels':int(valid.sum()),'coverage':float(valid.mean()),'median_disparity_px':float(np.median(disparity[valid])) if valid.any() else 0.0,'vertices':int(mask.sum())})
    if len(vertices) < 3 or not faces:
        fail('No usable dense mesh; check camera poses, texture and stereo parameters')
    fusion_report = None
    if fuse:
        coords = np.asarray(vertices); colour = np.asarray(colors,dtype=np.float64)
        support = np.zeros(len(coords),dtype=np.int32)
        reprojection = {'consistent':0,'occluded':0,'conflict':0,'outside':0,'unknown_depth':0,'tolerance_m':fusion_radius,'absolute_differences_m':[]}
        for start,end in pair_ranges:
            for other_start,other_end in pair_ranges:
                if start == other_start: continue
                distance,_ = cKDTree(coords[other_start:other_end]).query(coords[start:end],distance_upper_bound=fusion_radius,workers=1)
                consistent,occluded,conflict,outside,unknown,delta = reprojection_check(coords[start:end],*depth_maps[pair_ranges.index((other_start,other_end))],fusion_radius)
                support[start:end] += np.isfinite(distance) & consistent
                for key, mask in [('consistent',consistent),('occluded',occluded),('conflict',conflict),('outside',outside),('unknown_depth',unknown)]: reprojection[key] += int(mask.sum())
                reprojection['absolute_differences_m'].extend(np.abs(delta[consistent]).tolist())
        kept = support > 0
        if kept.sum() < 3: fail('Fusion found insufficient cross-view geometric consistency')
        # Quantize consistent points, average positions and colors, and remap faces.
        indices = np.flatnonzero(kept)
        keys = np.floor(coords[kept]/fusion_radius).astype(np.int64)
        _, inverse, counts = np.unique(keys,axis=0,return_inverse=True,return_counts=True)
        sums = np.zeros((len(counts),3)); color_sums = np.zeros_like(sums)
        np.add.at(sums,inverse,coords[kept]); np.add.at(color_sums,inverse,colour[kept])
        remap = np.full(len(coords),-1,dtype=np.int64); remap[indices]=inverse
        original_faces = np.asarray(faces,dtype=np.int64); mapped=remap[original_faces]
        valid=(mapped>=0).all(axis=1) & (mapped[:,0]!=mapped[:,1]) & (mapped[:,1]!=mapped[:,2]) & (mapped[:,0]!=mapped[:,2])
        mapped=mapped[valid]; _,unique=np.unique(np.sort(mapped,axis=1),axis=0,return_index=True); mapped=mapped[np.sort(unique)]
        if not len(mapped): fail('Fusion removed all faces; decrease fusion radius')
        differences=reprojection.pop('absolute_differences_m')
        reprojection['median_consistent_depth_difference_m']=float(np.median(differences)) if differences else None
        reprojection['max_consistent_depth_difference_m']=float(np.max(differences)) if differences else None
        fusion_report={'reprojection':reprojection,'input_vertices':len(vertices),'input_faces':len(faces),'consistent_vertices':int(kept.sum()),'output_vertices':len(counts),'output_faces':len(mapped),'radius_m':fusion_radius,'mean_supporting_other_pairs':float(support[kept].mean()),'mean_color_samples_per_voxel':float(counts.mean())}
        vertices=(sums/counts[:,None]).tolist(); colors=np.rint(color_sums/counts[:,None]).clip(0,255).astype(np.uint8).tolist(); faces=mapped.tolist()
    output.mkdir(parents=True)
    ply = output / 'reconstruction.ply'
    with ply.open('w',encoding='ascii',newline='\n') as f:
        f.write(f'ply\nformat ascii 1.0\nelement vertex {len(vertices)}\nproperty float x\nproperty float y\nproperty float z\nproperty uchar red\nproperty uchar green\nproperty uchar blue\nelement face {len(faces)}\nproperty list uchar int vertex_indices\nend_header\n')
        for point,color in zip(vertices,colors):
            f.write('%.7f %.7f %.7f %d %d %d\n' % (*point,*color))
        for face in faces:
            f.write('3 %d %d %d\n' % tuple(face))
    coords = np.array(vertices)
    report = {'method':'calibrated CPU OpenCV StereoSGBM','units':'meters','views':len(views),'pairs':pairs,'vertices':len(vertices),'faces':len(faces),'bounds_min_m':coords.min(axis=0).tolist(),'bounds_max_m':coords.max(axis=0).tolist(),'limitations':['known camera poses and intrinsics required','adjacent stereo patches are not globally fused or watertight','scale derives from supplied camera translations']}
    if fusion_report is not None:
        report['fusion'] = fusion_report
        report['limitations'][1] = 'voxel-fused stereo patches may contain holes and are not watertight'
    if pose_info is not None:
        report['pose_estimation'] = pose_info
        report['limitations'][0] = 'intrinsics and baseline required; pose estimated from image features'
    (output/'report.json').write_text(json.dumps(report,indent=2),encoding='utf-8')
    return report


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--images',required=True); parser.add_argument('--cameras',required=True); parser.add_argument('--out',required=True)
    parser.add_argument('--max-depth',type=float,required=True);parser.add_argument('--min-depth',type=float,default=.1)
    parser.add_argument('--disparities',type=int,default=128);parser.add_argument('--block-size',type=int,default=5);parser.add_argument('--stride',type=int,default=2);parser.add_argument('--max-edge',type=float,default=.15)
    parser.add_argument('--fuse',action='store_true',help='Fuse consistent known-pose stereo patches')
    parser.add_argument('--fusion-radius',type=float,default=.06)
    parser.add_argument('--max-points',type=int,default=500000)
    parser.add_argument('--max-depth-mib',type=int,default=256)
    parser.add_argument('--infer-pose',action='store_true',help='Estimate pose for exactly two views using ORB and essential matrix')
    parser.add_argument('--baseline',type=float,help='Known physical stereo baseline in metres, required with --infer-pose')
    parser.add_argument('--blender',help='Blender executable; import the PLY and save a .blend and .glb')
    args=parser.parse_args()
    report=reconstruct(args.images,args.cameras,args.out,max_depth=args.max_depth,min_depth=args.min_depth,disparities=args.disparities,block_size=args.block_size,stride=args.stride,max_edge=args.max_edge,infer_pose=args.infer_pose,baseline=args.baseline,fuse=args.fuse,fusion_radius=args.fusion_radius,max_points=args.max_points,max_depth_mib=args.max_depth_mib)
    if args.blender:
        script=Path(__file__).with_name('atlas_photogrammetry_import.py')
        subprocess.run([args.blender,'--background','--factory-startup','--python',str(script),'--',str(Path(args.out).resolve())],check=True)
    print(json.dumps(report,indent=2))

if __name__=='__main__':
    try: main()
    except (ValueError, OSError, KeyError, cv2.error, subprocess.CalledProcessError) as error:
        print(f'Photogrammetry failed: {error}',file=sys.stderr);sys.exit(1)
