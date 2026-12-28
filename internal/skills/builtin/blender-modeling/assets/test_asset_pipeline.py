"""Independent checks for produced binary glTF assets and manifest."""
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[5]
PIPELINE = Path(__file__).with_name('atlas_asset_pipeline.py')
ASSET = ROOT / 'dist' / 'water-wheel'


def read_glb(path):
    data = path.read_bytes()
    magic, version, length = struct.unpack_from('<4sII', data)
    if magic != b'glTF' or version != 2 or length != len(data):
        raise ValueError(f'Invalid GLB header: {path}')
    chunk_length, chunk_type = struct.unpack_from('<I4s', data, 12)
    if chunk_type != b'JSON':
        raise ValueError('Missing glTF JSON chunk')
    return json.loads(data[20:20 + chunk_length])


class AssetPipelineTest(unittest.TestCase):
    @unittest.skipUnless(ASSET.exists(), 'Generated water wheel is not present')
    def test_packaged_lods_are_real_meshes(self):
        manifest = json.loads((ASSET / 'manifest.json').read_text(encoding='utf-8'))
        self.assertEqual(manifest['source']['provenance'], 'generated-original')
        self.assertTrue((ASSET / manifest['source']['path']).is_file())
        previous = float('inf')
        for lod in manifest['lods']:
            path = ASSET / lod['file']
            document = read_glb(path)
            self.assertEqual(path.stat().st_size, lod['bytes'])
            self.assertTrue(document['meshes'])
            self.assertTrue(document['materials'])
            triangle_count = sum(document['accessors'][primitive['indices']]['count'] // 3
                for mesh in document['meshes'] for primitive in mesh['primitives'])
            self.assertEqual(triangle_count, lod['triangles'])
            self.assertLess(triangle_count, previous)
            previous = triangle_count

    def test_pbr_lods_embed_complete_material_textures(self):
        base = ROOT / 'dist' / 'water-wheel-pbr'
        if not base.exists():
            self.skipTest('Generated PBR wheel is not present')
        manifest = json.loads((base / 'manifest.json').read_text(encoding='utf-8'))
        for lod in manifest['lods']:
            path = base / lod['file']
            self.assertEqual(path.stat().st_size, lod['bytes'])
            document = read_glb(path)
            self.assertTrue(document.get('images'))
            self.assertTrue(all('bufferView' in image for image in document['images']))
            for material in document['materials']:
                pbr = material['pbrMetallicRoughness']
                self.assertIn('baseColorTexture', pbr)
                self.assertIn('metallicRoughnessTexture', pbr)
                self.assertIn('normalTexture', material)
    def test_baked_fixture_embeds_normal_texture(self):
        path = ROOT / 'dist' / 'bake-validation' / 'baked.glb'
        if not path.exists():
            self.skipTest('Generated bake fixture is not present')
        document = read_glb(path)
        self.assertTrue(document.get('images'))
        self.assertTrue(any('normalTexture' in material for material in document['materials']))
        self.assertGreater((path.parent / 'normal.png').stat().st_size, 100)

    @unittest.skipUnless(os.environ.get('ATLAS_BLENDER') and ASSET.exists(), 'ATLAS_BLENDER and generated asset are required')
    def test_existing_destination_is_not_modified(self):
        with tempfile.TemporaryDirectory() as tmp:
            destination = Path(tmp) / 'output'
            destination.mkdir()
            sentinel = destination / 'sentinel'
            sentinel.write_text('keep', encoding='utf-8')
            result = subprocess.run([os.environ['ATLAS_BLENDER'], '--background', '--python-exit-code', '1', '--python', str(PIPELINE), '--', '--source', str(ASSET / 'atlas-water-wheel.blend'), '--output', str(destination), '--asset-id', 'wheel', '--collection', 'WaterWheel', '--author', 'Atlas', '--license', 'generated-original'], capture_output=True, text=True)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn('Output already exists', result.stderr + result.stdout)
            self.assertEqual(sentinel.read_text(encoding='utf-8'), 'keep')


if __name__ == '__main__':
    unittest.main()


