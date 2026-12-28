"""Real Cycles bake integration, source protection and embedded GLB tests."""
import hashlib
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest

BLENDER = os.environ.get('ATLAS_BLENDER')
HERE = Path(__file__).parent


def blender(*args):
    return subprocess.run([BLENDER, '-b', '--python-exit-code', '1', *map(str, args)], capture_output=True, text=True, timeout=120)


@unittest.skipUnless(BLENDER, 'Set ATLAS_BLENDER')
class BakeMapsTest(unittest.TestCase):
    def test_real_bake_and_reopen(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            source, out = root / 'source.blend', root / 'result'
            result = blender('--python', HERE / 'atlas_bake_maps_fixture.py', '--', source)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            digest = hashlib.sha256(source.read_bytes()).digest()
            args = ['--python', HERE / 'atlas_normal_bake.py', '--', '--source', source, '--high', 'High', '--low', 'Low', '--output', out, '--size', '128', '--cage-distance', '0.3', '--samples', '32', '--maps', 'normal,albedo,ao']
            result = blender(*args)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertEqual(digest, hashlib.sha256(source.read_bytes()).digest())
            verify = root / 'verify.py'
            verify.write_text("""import bpy, sys
bpy.ops.wm.open_mainfile(filepath=sys.argv[-1])
m=bpy.data.objects['Low'].active_material
n={node.name:node for node in m.node_tree.nodes}
for kind, cs in [('normal','Non-Color'),('ao','Non-Color'),('albedo','sRGB')]:
 image=n['Atlas bake '+kind].image
 assert image.packed_file and image.colorspace_settings.name==cs
 values=list(image.pixels)
 if kind=='ao': assert sum(1 for v in values[0::4] if 0.05<v<0.95)>100
 if kind=='albedo':
  center=(64*128+64)*4
  assert values[center]>values[center+1]>values[center+2]>0.01, values[center:center+3]
assert any(l.to_node.type=='BSDF_PRINCIPLED' and l.to_socket.name=='Base Color' and l.from_node.name=='Atlas bake albedo' for l in m.node_tree.links)
assert any(l.to_node.type=='NORMAL_MAP' and l.from_node.name=='Atlas bake normal' for l in m.node_tree.links)
assert any(l.to_socket.name=='Occlusion' and l.from_node.name=='Atlas bake ao' for l in m.node_tree.links)
""", encoding='utf-8')
            result = blender('--python', verify, '--', out / 'baked.blend')
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            data = (out / 'baked.glb').read_bytes()
            length = struct.unpack_from('<I', data, 12)[0]
            doc = json.loads(data[20:20 + length])
            material = doc['materials'][0]
            self.assertIn('normalTexture', material)
            self.assertIn('occlusionTexture', material)
            self.assertIn('baseColorTexture', material['pbrMetallicRoughness'])
            self.assertTrue(all('bufferView' in img for img in doc['images']))
            for kind in ('normal', 'albedo', 'ao'):
                self.assertGreater((out / (kind + '.png')).stat().st_size, 100)
            collision = blender(*args)
            self.assertNotEqual(collision.returncode, 0)
            self.assertTrue((out / 'baked.glb').is_file())


if __name__ == '__main__':
    unittest.main()
