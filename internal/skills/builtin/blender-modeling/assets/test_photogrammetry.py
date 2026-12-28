import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import numpy as np
import cv2

HERE=Path(__file__).resolve().parent

class CalibratedStereoTest(unittest.TestCase):
    def test_reprojection_classifies_depth_and_occlusion(self):
        from atlas_photogrammetry import reprojection_check
        depth=np.full((3,3),2.0); depth[0,0]=np.nan
        points=np.array([[0,0,2],[0,0,3],[0,0,1],[20,0,2],[0,0,-1]],dtype=float)
        projection=np.array([[1,0,1,0],[0,1,1,0],[0,0,1,0]],dtype=float)
        good,occluded,conflict,outside,unknown,delta=reprojection_check(points,depth,np.eye(3),np.zeros(3),np.eye(3),projection,.1)
        self.assertEqual(good.tolist(),[True,False,False,False,False])
        self.assertTrue(occluded[1]);self.assertTrue(conflict[2]);self.assertTrue(outside[3]);self.assertTrue(outside[4])
        self.assertAlmostEqual(delta[1],1)

    def test_real_blender_images_produce_measured_geometry(self):
        blender=os.environ.get('ATLAS_TEST_BLENDER')
        if not blender:
            self.skipTest('Set ATLAS_TEST_BLENDER to a Blender executable')
        with tempfile.TemporaryDirectory() as tmp:
            root=Path(tmp); images=root/'input'; out=root/'result'
            subprocess.run([blender,'--background','--factory-startup','--python',str(HERE/'atlas_photogrammetry_fixture.py'),'--',str(images)],check=True,stdout=subprocess.DEVNULL)
            original={p.name:hashlib.sha256(p.read_bytes()).hexdigest() for p in images.iterdir()}
            subprocess.run([sys.executable,str(HERE/'atlas_photogrammetry.py'),'--images',str(images),'--cameras',str(images/'cameras.json'),'--out',str(out),'--max-depth','5','--stride','3','--max-edge','.12','--blender',blender],check=True,stdout=subprocess.DEVNULL)
            self.assertEqual(original,{p.name:hashlib.sha256(p.read_bytes()).hexdigest() for p in images.iterdir()})
            report=json.loads((out/'report.json').read_text())
            self.assertGreater(report['vertices'],20000);self.assertGreater(report['faces'],20000)
            self.assertTrue(all(p['coverage']>.3 and abs(p['baseline_m']-.36)<.001 for p in report['pairs']))
            self.assertTrue((out/'reconstruction.glb').stat().st_size>10000);self.assertTrue((out/'reconstruction.blend').stat().st_size>10000)
            with (out/'reconstruction.ply').open() as f:
                while f.readline().strip()!='end_header': pass
                points=np.loadtxt(f,max_rows=report['vertices'],usecols=(0,1,2))
            self.assertGreater(np.mean(np.abs(points[:,2])<.05),.85)
            self.assertGreater(np.percentile(points[:,2],99),.25)
            fused=root/'fused'
            subprocess.run([sys.executable,str(HERE/'atlas_photogrammetry.py'),'--images',str(images),'--cameras',str(images/'cameras.json'),'--out',str(fused),'--max-depth','5','--stride','3','--fuse','--fusion-radius','.04'],check=True,stdout=subprocess.DEVNULL)
            fusion=json.loads((fused/'report.json').read_text())['fusion']
            self.assertEqual(fusion['input_vertices'],report['vertices'])
            self.assertGreater(fusion['output_faces'],1000)
            self.assertLess(fusion['output_vertices'],fusion['input_vertices'])
            self.assertGreater(fusion['consistent_vertices'],1000)
            calibration=json.loads((images/'cameras.json').read_text())
            calibration['views']=[{'file':v['file']} for v in calibration['views'][:2]]
            inferred=root/'inferred.json'; inferred.write_text(json.dumps(calibration))
            auto=root/'auto'
            command=[sys.executable,str(HERE/'atlas_photogrammetry.py'),'--images',str(images),'--cameras',str(inferred),'--out',str(auto),'--max-depth','5','--stride','3','--max-edge','.12','--infer-pose','--baseline','.36']
            subprocess.run(command,check=True,stdout=subprocess.DEVNULL)
            auto_report=json.loads((auto/'report.json').read_text())
            self.assertGreater(auto_report['pose_estimation']['cheirality_inliers'],25)
            self.assertGreater(auto_report['pose_estimation']['median_parallax_degrees'],.5)
            self.assertGreater(auto_report['faces'],10000)
            self.assertAlmostEqual(auto_report['pairs'][0]['baseline_m'],.36,places=4)
            with (auto/'reconstruction.ply').open() as f:
                while f.readline().strip()!='end_header': pass
                auto_points=np.loadtxt(f,max_rows=auto_report['vertices'],usecols=(0,1,2))
            self.assertGreater(np.mean(np.abs(auto_points[:,2]-4)<.15),.8)
            calibration['views'][1]['file']=calibration['views'][0]['file']; inferred.write_text(json.dumps(calibration))
            command[command.index(str(auto))]=str(root/'zero-parallax')
            rejected=subprocess.run(command,capture_output=True,text=True)
            self.assertNotEqual(rejected.returncode,0);self.assertFalse((root/'zero-parallax').exists())
            self.assertRegex(rejected.stderr,'(?i)(parallax|cheirality|inliers|essential)')
            blank=root/'blank'; blank.mkdir()
            for name in ('a.png','b.png'):
                cv2.imencode('.png',np.zeros((480,640,3),dtype=np.uint8))[1].tofile(blank/name)
            calibration['views']=[{'file':'a.png'},{'file':'b.png'}]; inferred.write_text(json.dumps(calibration))
            command[command.index(str(images))]=str(blank)
            command[command.index(str(root/'zero-parallax'))]=str(root/'no-features')
            rejected=subprocess.run(command,capture_output=True,text=True)
            self.assertNotEqual(rejected.returncode,0);self.assertIn('Insufficient feature matches',rejected.stderr)
            self.assertFalse((root/'no-features').exists())
            failed=subprocess.run([sys.executable,str(HERE/'atlas_photogrammetry.py'),'--images',str(images),'--cameras',str(images/'cameras.json'),'--out',str(images/'unsafe'),'--max-depth','5'],capture_output=True,text=True)
            self.assertNotEqual(failed.returncode,0);self.assertFalse((images/'unsafe').exists())

if __name__=='__main__': unittest.main()
