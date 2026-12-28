"""Bake high-to-low normal, diffuse albedo and ambient occlusion maps in Cycles."""
import argparse
import math
import os
from pathlib import Path
import shutil
import sys
import tempfile

import bpy


def run():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', required=True)
    parser.add_argument('--high', required=True)
    parser.add_argument('--low', required=True)
    parser.add_argument('--output', required=True)
    parser.add_argument('--size', type=int, default=1024)
    parser.add_argument('--cage-distance', type=float, default=0.05)
    parser.add_argument('--ray-distance', type=float, default=0.0)
    parser.add_argument('--maps', default='normal', help='Comma-separated normal,albedo,ao (default: normal)')
    parser.add_argument('--samples', type=int, default=16)
    args = parser.parse_args(sys.argv[sys.argv.index('--') + 1:] if '--' in sys.argv else [])
    source = Path(args.source).resolve(strict=True)
    target = Path(args.output).resolve()
    maps = args.maps.split(',')
    if target.exists():
        raise FileExistsError(f'Output already exists: {target}')
    if source.suffix.lower() != '.blend':
        raise ValueError('Source must be a .blend file')
    if len(set(maps)) != len(maps) or not maps or any(m not in ('normal', 'albedo', 'ao') for m in maps):
        raise ValueError('Maps must be distinct names from normal,albedo,ao')
    if args.size < 16 or args.size > 8192 or args.samples < 1 or args.samples > 4096 or not all(math.isfinite(x) and x >= 0 for x in (args.cage_distance, args.ray_distance)):
        raise ValueError('Invalid texture size, samples or bake distances')
    bpy.ops.wm.open_mainfile(filepath=str(source))
    high = bpy.data.objects.get(args.high)
    low = bpy.data.objects.get(args.low)
    if high is None or low is None or high == low or high.type != 'MESH' or low.type != 'MESH':
        raise ValueError('High and low must name two different mesh objects')
    if not low.data.uv_layers.active or not low.data.polygons:
        raise ValueError('Low mesh must have faces and an active UV map')
    if not high.data.polygons:
        raise ValueError('High mesh must have faces')
    target.parent.mkdir(parents=True, exist_ok=True)
    stage = Path(tempfile.mkdtemp(prefix='.atlas-bake-', dir=target.parent))
    try:
        scene = bpy.context.scene
        scene.render.engine = 'CYCLES'
        scene.cycles.device = 'CPU'
        scene.cycles.samples = args.samples
        scene.render.bake.use_selected_to_active = True
        scene.render.bake.cage_extrusion = args.cage_distance
        scene.render.bake.max_ray_distance = args.ray_distance
        scene.render.bake.margin = 8
        # A shared mesh must not redirect the high object's materials to the bake target.
        low.data = low.data.copy()
        if not low.data.materials:
            low.data.materials.append(bpy.data.materials.new('Baked material'))
        materials = []
        for slot in low.material_slots:
            if slot.material is None:
                raise ValueError('Low mesh has an empty material slot')
            slot.material = slot.material.copy()
            mat = slot.material
            mat.use_nodes = True
            if not any(n.type == 'BSDF_PRINCIPLED' for n in mat.node_tree.nodes):
                raise ValueError(f'Material {mat.name} has no Principled BSDF')
            materials.append(mat)
        bpy.ops.object.select_all(action='DESELECT')
        high.hide_set(False)
        low.hide_set(False)
        high.select_set(True)
        low.select_set(True)
        bpy.context.view_layer.objects.active = low
        baked = {}
        targets = {}
        for kind in maps:
            image = bpy.data.images.new('Atlas baked ' + kind, width=args.size, height=args.size, alpha=False, float_buffer=False)
            image.colorspace_settings.name = 'sRGB' if kind == 'albedo' else 'Non-Color'
            targets[kind] = []
            for mat in materials:
                nodes = mat.node_tree.nodes
                tex = nodes.new('ShaderNodeTexImage')
                tex.name = 'Atlas bake ' + kind
                tex.image = image
                nodes.active = tex
                targets[kind].append(tex)
            if kind == 'normal':
                result = bpy.ops.object.bake(type='NORMAL', normal_space='TANGENT')
            elif kind == 'albedo':
                result = bpy.ops.object.bake(type='DIFFUSE', pass_filter={'COLOR'})
            else:
                result = bpy.ops.object.bake(type='AO')
            if 'FINISHED' not in result:
                raise RuntimeError(f'{kind} bake did not finish: {result}')
            image.filepath_raw = str(stage / f'{kind}.png')
            image.file_format = 'PNG'
            image.save()
            if not (stage / f'{kind}.png').is_file() or (stage / f'{kind}.png').stat().st_size == 0:
                raise RuntimeError(f'{kind} map was not written')
            image.pack()
            image.filepath = f'//{kind}.png'
            baked[kind] = image
        for index, mat in enumerate(materials):
            nodes, links = mat.node_tree.nodes, mat.node_tree.links
            bsdf = next(node for node in nodes if node.type == 'BSDF_PRINCIPLED')
            if 'normal' in baked:
                normal = nodes.new('ShaderNodeNormalMap')
                links.new(targets['normal'][index].outputs['Color'], normal.inputs['Color'])
                links.new(normal.outputs['Normal'], bsdf.inputs['Normal'])
            if 'albedo' in baked:
                links.new(targets['albedo'][index].outputs['Color'], bsdf.inputs['Base Color'])
            if 'ao' in baked:
                # glTF exporter recognises this material output group and socket.
                group = bpy.data.node_groups.get('glTF Material Output')
                if group is None:
                    group = bpy.data.node_groups.new('glTF Material Output', 'ShaderNodeTree')
                    group.interface.new_socket(name='Occlusion', in_out='INPUT', socket_type='NodeSocketFloat')
                if group.interface.items_tree.get('Occlusion') is None:
                    raise ValueError('Existing glTF Material Output group lacks Occlusion socket')
                node = nodes.new('ShaderNodeGroup')
                node.node_tree = group
                links.new(targets['ao'][index].outputs['Color'], node.inputs['Occlusion'])
        bpy.ops.wm.save_as_mainfile(filepath=str(stage / 'baked.blend'), relative_remap=False)
        bpy.ops.object.select_all(action='DESELECT')
        low.select_set(True)
        bpy.context.view_layer.objects.active = low
        bpy.ops.export_scene.gltf(filepath=str(stage / 'baked.glb'), export_format='GLB', use_selection=True, export_apply=True)
        os.rename(stage, target)
    finally:
        if stage.exists():
            shutil.rmtree(stage)


if __name__ == '__main__':
    try:
        run()
    except Exception as exc:
        print(f'Texture bake failed: {exc}', file=sys.stderr)
        raise
