"""Blender integration tests for atlas_modeling.py (set ATLAS_BLENDER)."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

BLENDER = os.environ.get('ATLAS_BLENDER')
CLI = Path(__file__).with_name('atlas_modeling.py')
ASSET_PIPELINE = Path(__file__).with_name('atlas_asset_pipeline.py')


def blender(*args):
    result = subprocess.run([BLENDER, '-b', '--python-exit-code', '1', *map(str, args)], capture_output=True, text=True, timeout=120)
    return result


@unittest.skipUnless(BLENDER, 'Set ATLAS_BLENDER to Blender 4.3+')
class ModelingIntegration(unittest.TestCase):
    def test_quadriflow_scatter_and_source_protection(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source, output = root / 'source.blend', root / 'result.blend'
            fixture = root / 'fixture.py'
            fixture.write_text("""import bpy, sys
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_uv_sphere_add(segments=32, ring_count=16)
bpy.context.object.name='Organic'
bpy.ops.mesh.primitive_cube_add(size=0.1, location=(4,0,0))
bpy.context.object.name='ScatterItem'
bpy.ops.wm.save_as_mainfile(filepath=sys.argv[-1])
""", encoding='utf-8')
            setup = blender('--python', fixture, '--', source)
            self.assertEqual(setup.returncode, 0, setup.stdout + setup.stderr)
            digest = hashlib.sha256(source.read_bytes()).digest()
            args = ['--python', CLI, '--', '--source', source, '--object', 'Organic', '--output', output, '--voxel-size', '0.1', '--smooth-iterations', '2', '--detail', '0.01', '--quadriflow', '300', '--uv', '--bevel', '0.003', '--weighted-normals', '--subdivision', '1', '--scatter-object', 'ScatterItem', '--scatter-density', '2', '--scatter-seed', '7']
            result = blender(*args)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertIn('QuadriFlow: Remeshing completed', result.stdout)
            self.assertEqual(digest, hashlib.sha256(source.read_bytes()).digest())
            report = json.loads(output.with_suffix('.json').read_text())
            self.assertIn('quadriflow', report['operations'])
            verify = root / 'verify.py'
            verify.write_text("""import bpy, sys
bpy.ops.wm.open_mainfile(filepath=sys.argv[-1])
o=bpy.data.objects['Organic_AtlasModel']
assert len(o.data.polygons)>0 and all(len(p.vertices)==4 for p in o.data.polygons)
assert o.data.uv_layers.active
assert any(m.type=='SHRINKWRAP' and m.target for m in o.modifiers)
n=next(m for m in o.modifiers if m.type=='NODES')
assert any(x.bl_idname=='GeometryNodeDistributePointsOnFaces' for x in n.node_group.nodes)
def faces():
 e=o.evaluated_get(bpy.context.evaluated_depsgraph_get()); m=e.to_mesh(); count=len(m.polygons); e.to_mesh_clear(); return count
with_nodes=faces(); n.show_viewport=False; bpy.context.view_layer.update(); without_nodes=faces()
assert with_nodes>without_nodes, (with_nodes, without_nodes)
""", encoding='utf-8')
            checked = blender('--python', verify, '--', output)
            self.assertEqual(checked.returncode, 0, checked.stdout + checked.stderr)
            original = output.read_bytes()
            repeated = blender(*args)
            self.assertNotEqual(repeated.returncode, 0)
            self.assertEqual(original, output.read_bytes())

    def test_glb_input(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            source, output = root / 'source.glb', root / 'result.blend'
            fixture = root / 'fixture.py'
            fixture.write_text("""import bpy, sys
bpy.ops.wm.read_factory_settings(use_empty=True)
bpy.ops.mesh.primitive_cube_add()
bpy.context.object.name='Target'
bpy.context.object.data.materials.append(bpy.data.materials.new('Fixture'))
bpy.ops.export_scene.gltf(filepath=sys.argv[-1], export_format='GLB')
""", encoding='utf-8')
            result = blender('--python', fixture, '--', source)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            result = blender('--python', CLI, '--', '--source', source, '--object', 'Target', '--output', output, '--subdivision', '1', '--uv')
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            self.assertTrue(output.is_file())
            exported = blender('--python', ASSET_PIPELINE, '--', '--source', output, '--object', 'Target_AtlasModel', '--output', root / 'export', '--asset-id', 'fixture', '--author', 'Atlas', '--license', 'generated-original', '--ratios', '1,0.5')
            self.assertEqual(exported.returncode, 0, exported.stdout + exported.stderr)
            self.assertTrue((root / 'export' / 'fixture-lod0.glb').is_file())


if __name__ == '__main__':
    unittest.main()

