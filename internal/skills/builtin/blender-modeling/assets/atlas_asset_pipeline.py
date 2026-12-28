"""Convert a Blender collection or object to independently loadable GLB LODs.

Run with Blender --background --python atlas_asset_pipeline.py -- --help.
The input file is never saved. Output directories must not already exist.
"""
import argparse
import json
import math
import os
from pathlib import Path
import shutil
import sys
import tempfile

import bpy
from mathutils import Vector


def arguments():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', required=True)
    parser.add_argument('--output', required=True)
    parser.add_argument('--asset-id', required=True)
    select = parser.add_mutually_exclusive_group(required=True)
    select.add_argument('--collection')
    select.add_argument('--object')
    parser.add_argument('--author', required=True)
    parser.add_argument('--license', required=True, dest='license_name', help='License identifier or generated-original')
    parser.add_argument('--ratios', default='1,0.5,0.25')
    parser.add_argument('--bevel', type=float, default=0)
    parser.add_argument('--weighted-normals', action='store_true')
    parser.add_argument('--max-triangles', type=int, default=None)
    parser.add_argument('--max-bytes', type=int, default=50000000)
    parser.add_argument('--max-dimension', type=float, default=100.0)
    return parser.parse_args(sys.argv[sys.argv.index('--') + 1:] if '--' in sys.argv else [])


def run():
    args = arguments()
    source = Path(args.source).resolve(strict=True)
    target = Path(args.output).resolve()
    if target.exists():
        raise FileExistsError(f'Output already exists: {target}')
    if not args.asset_id or any(c not in 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_' for c in args.asset_id):
        raise ValueError('Asset ID must contain only letters, digits, hyphens or underscores')
    ratios = [float(x) for x in args.ratios.split(',')]
    if not ratios or ratios[0] != 1 or any(not 0 < r <= 1 for r in ratios) or any(a <= b for a, b in zip(ratios, ratios[1:])):
        raise ValueError('LOD ratios must start with 1 and decrease strictly within (0, 1]')
    if args.bevel < 0 or (args.max_triangles is not None and args.max_triangles <= 0) or args.max_bytes <= 0 or args.max_dimension <= 0:
        raise ValueError('Bevel and budgets must be non-negative and budgets positive')
    if source.suffix.lower() == '.blend':
        bpy.ops.wm.open_mainfile(filepath=str(source))
    elif source.suffix.lower() == '.glb':
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.gltf(filepath=str(source))
    else:
        raise ValueError('Source must be .blend or .glb')
    if args.collection:
        collection = bpy.data.collections.get(args.collection)
        if collection is None:
            raise ValueError(f'Collection not found: {args.collection}')
        objects = [o for o in collection.all_objects if o.type == 'MESH']
    else:
        obj = bpy.data.objects.get(args.object)
        if obj is None or obj.type != 'MESH':
            raise ValueError(f'Mesh object not found: {args.object}')
        objects = [obj]
    if not objects:
        raise ValueError('Selection contains no mesh objects')
    for obj in objects:
        if not obj.data.materials or any(slot.material is None for slot in obj.material_slots):
            raise ValueError(f'Missing material on {obj.name}')
        if any(not math.isfinite(v) or abs(v) < 1e-9 for v in obj.scale):
            raise ValueError(f'Invalid object scale on {obj.name}')
    target.parent.mkdir(parents=True, exist_ok=True)
    stage = Path(tempfile.mkdtemp(prefix='.atlas-asset-', dir=target.parent))
    try:
        lods = []
        bounds = None
        materials = sorted({slot.material.name for obj in objects for slot in obj.material_slots if slot.material})
        for level, ratio in enumerate(ratios):
            copies = []
            for obj in objects:
                copy = obj.copy()
                copy.data = obj.data.copy()
                bpy.context.scene.collection.objects.link(copy)
                copy.matrix_world = obj.matrix_world.copy()
                copies.append(copy)
                bpy.ops.object.select_all(action='DESELECT')
                copy.select_set(True)
                bpy.context.view_layer.objects.active = copy
                if args.bevel:
                    modifier = copy.modifiers.new('Atlas bevel', 'BEVEL')
                    modifier.width = args.bevel
                    modifier.segments = 3
                if args.weighted_normals:
                    modifier = copy.modifiers.new('Atlas weighted normals', 'WEIGHTED_NORMAL')
                    modifier.keep_sharp = True
                if ratio < 1:
                    modifier = copy.modifiers.new('Atlas LOD', 'DECIMATE')
                    modifier.ratio = ratio
                if not copy.data.uv_layers:
                    bpy.ops.object.mode_set(mode='EDIT')
                    bpy.ops.mesh.select_all(action='SELECT')
                    bpy.ops.uv.smart_project(island_margin=0.02)
                    bpy.ops.object.mode_set(mode='OBJECT')
            depsgraph = bpy.context.evaluated_depsgraph_get()
            triangles = vertices = 0
            points = []
            for obj in copies:
                evaluated = obj.evaluated_get(depsgraph)
                mesh = evaluated.to_mesh()
                mesh.calc_loop_triangles()
                triangles += len(mesh.loop_triangles)
                vertices += len(mesh.vertices)
                points.extend(obj.matrix_world @ Vector(corner) for corner in evaluated.bound_box)
                evaluated.to_mesh_clear()
            mins = [min(p[i] for p in points) for i in range(3)]
            maxs = [max(p[i] for p in points) for i in range(3)]
            if max(maxs[i] - mins[i] for i in range(3)) > args.max_dimension:
                raise ValueError('Asset exceeds dimension budget (meters)')
            if args.max_triangles is not None and triangles > args.max_triangles:
                raise ValueError(f'LOD {level} exceeds triangle budget: {triangles}')
            if bounds is None:
                # glTF coordinates are X, Z, -Y.
                bounds = {'min': [mins[0], mins[2], -maxs[1]], 'max': [maxs[0], maxs[2], -mins[1]]}
            bpy.ops.object.select_all(action='DESELECT')
            for obj in copies:
                obj.select_set(True)
            filename = f'{args.asset_id}-lod{level}.glb'
            path = stage / filename
            bpy.ops.export_scene.gltf(filepath=str(path), export_format='GLB', use_selection=True, export_apply=True)
            size = path.stat().st_size
            if size > args.max_bytes:
                raise ValueError(f'LOD {level} exceeds byte budget: {size}')
            lods.append({'level': level, 'file': filename, 'ratio': ratio, 'triangles': triangles, 'vertices': vertices, 'bytes': size})
            for obj in copies:
                bpy.data.objects.remove(obj, do_unlink=True)
        manifest = {'schema_version': 1, 'asset_id': args.asset_id, 'source': {'path': source.name, 'author': args.author, 'provenance': 'generated-original' if args.license_name == 'generated-original' else 'licensed-source'}, 'units': 'meters', 'coordinate_system': 'glTF Y-up', 'bounds': bounds, 'materials': materials, 'budgets': {'max_triangles': args.max_triangles, 'max_bytes': args.max_bytes, 'max_dimension_meters': args.max_dimension}, 'lods': lods}
        if args.license_name != 'generated-original':
            manifest['source']['license'] = args.license_name
        (stage / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')
        os.rename(stage, target)
        print(json.dumps(manifest, indent=2))
    finally:
        if stage.exists():
            shutil.rmtree(stage)


if __name__ == '__main__':
    try:
        run()
    except Exception as exc:
        print(f'Asset pipeline failed: {exc}', file=sys.stderr)
        raise




