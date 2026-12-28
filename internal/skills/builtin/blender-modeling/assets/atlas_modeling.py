"""Model a copy of a mesh from .blend or GLB using Blender's native operators.

Run Blender with --background --python-exit-code 1 --python this_file -- --help.
Output is a new .blend plus a JSON report; source and existing targets are kept.
"""
import argparse
import json
import math
import os
from pathlib import Path
import sys
import tempfile

import bpy
from mathutils import noise


def parse():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source', required=True)
    p.add_argument('--object', required=True, help='Exact mesh object name')
    p.add_argument('--output', required=True, help='New .blend path')
    p.add_argument('--subdivision', type=int, default=0)
    p.add_argument('--bevel', type=float, default=0)
    p.add_argument('--weighted-normals', action='store_true')
    p.add_argument('--voxel-size', type=float, default=0)
    p.add_argument('--smooth-iterations', type=int, default=0)
    p.add_argument('--detail', type=float, default=0)
    p.add_argument('--detail-frequency', type=float, default=3)
    p.add_argument('--quadriflow', type=int, default=0, metavar='FACES')
    p.add_argument('--uv', action='store_true')
    p.add_argument('--scatter-object', help='Existing object to instance on selected surface')
    p.add_argument('--scatter-density', type=float, default=1)
    p.add_argument('--scatter-seed', type=int, default=0)
    return p.parse_args(sys.argv[sys.argv.index('--') + 1:] if '--' in sys.argv else [])


def activate(obj):
    bpy.ops.object.select_all(action='DESELECT')
    obj.hide_set(False)
    obj.select_set(True)
    bpy.context.view_layer.objects.active = obj


def evaluate(obj):
    dg = bpy.context.evaluated_depsgraph_get()
    evaluated = obj.evaluated_get(dg)
    mesh = evaluated.to_mesh()
    try:
        mesh.calc_loop_triangles()
        return {'vertices': len(mesh.vertices), 'faces': len(mesh.polygons), 'triangles': len(mesh.loop_triangles)}
    finally:
        evaluated.to_mesh_clear()


def scatter_nodes(obj, instance, density, seed):
    group = bpy.data.node_groups.new('Atlas surface scatter', 'GeometryNodeTree')
    group.interface.new_socket(name='Geometry', in_out='INPUT', socket_type='NodeSocketGeometry')
    group.interface.new_socket(name='Geometry', in_out='OUTPUT', socket_type='NodeSocketGeometry')
    nodes, links = group.nodes, group.links
    group_in = nodes.new('NodeGroupInput')
    group_out = nodes.new('NodeGroupOutput')
    distribute = nodes.new('GeometryNodeDistributePointsOnFaces')
    distribute.inputs['Density'].default_value = density
    distribute.inputs['Seed'].default_value = seed
    object_info = nodes.new('GeometryNodeObjectInfo')
    object_info.inputs['Object'].default_value = instance
    object_info.inputs['As Instance'].default_value = True
    instances = nodes.new('GeometryNodeInstanceOnPoints')
    realize = nodes.new('GeometryNodeRealizeInstances')
    join = nodes.new('GeometryNodeJoinGeometry')
    links.new(group_in.outputs['Geometry'], distribute.inputs['Mesh'])
    links.new(distribute.outputs['Points'], instances.inputs['Points'])
    links.new(distribute.outputs['Rotation'], instances.inputs['Rotation'])
    links.new(object_info.outputs['Geometry'], instances.inputs['Instance'])
    links.new(instances.outputs['Instances'], realize.inputs['Geometry'])
    links.new(realize.outputs['Geometry'], join.inputs['Geometry'])
    links.new(group_in.outputs['Geometry'], join.inputs['Geometry'])
    links.new(join.outputs['Geometry'], group_out.inputs['Geometry'])
    modifier = obj.modifiers.new('Atlas surface scatter', 'NODES')
    modifier.node_group = group
    return group


def run():
    a = parse()
    source = Path(a.source).resolve(strict=True)
    output = Path(a.output).resolve()
    report_path = output.with_suffix('.json')
    if output.suffix.lower() != '.blend' or output.exists() or report_path.exists() or source == output:
        raise ValueError('Output must be a new .blend path with an unused .json report path')
    if not all(math.isfinite(v) for v in (a.bevel, a.voxel_size, a.detail, a.detail_frequency, a.scatter_density)) or 0 < a.quadriflow < 4:
        raise ValueError('Parameters must be finite; QuadriFlow requires at least four target faces')
    if a.subdivision not in range(0, 5) or a.bevel < 0 or a.voxel_size < 0 or a.smooth_iterations not in range(0, 101) or a.detail < 0 or a.detail_frequency <= 0 or a.quadriflow < 0 or a.scatter_density <= 0:
        raise ValueError('Invalid modeling parameters')
    if not any((a.subdivision, a.bevel, a.weighted_normals, a.voxel_size, a.smooth_iterations, a.detail, a.quadriflow, a.uv, a.scatter_object)):
        raise ValueError('Select at least one operation')
    if source.suffix.lower() == '.blend':
        bpy.ops.wm.open_mainfile(filepath=str(source))
    elif source.suffix.lower() == '.glb':
        bpy.ops.wm.read_factory_settings(use_empty=True)
        bpy.ops.import_scene.gltf(filepath=str(source))
    else:
        raise ValueError('Input must be .blend or .glb')
    original = bpy.data.objects.get(a.object)
    if original is None or original.type != 'MESH' or len(original.data.polygons) == 0:
        raise ValueError(f'Nonempty mesh object not found: {a.object}')
    instance = bpy.data.objects.get(a.scatter_object) if a.scatter_object else None
    if a.scatter_object and (instance is None or instance == original or instance.type != 'MESH'):
        raise ValueError('Scatter object must name another mesh object')
    obj = original.copy()
    obj.data = original.data.copy()
    obj.name = original.name + '_AtlasModel'
    bpy.context.scene.collection.objects.link(obj)
    obj.matrix_world = original.matrix_world.copy()
    original.hide_render = True
    original.hide_set(True)
    activate(obj)
    before = evaluate(obj)
    operations = []
    if a.voxel_size:
        obj.data.remesh_voxel_size = a.voxel_size
        bpy.ops.object.voxel_remesh()
        operations.append('voxel_remesh')
    if a.smooth_iterations:
        mod = obj.modifiers.new('Organic smoothing', 'SMOOTH')
        mod.factor = 0.5
        mod.iterations = a.smooth_iterations
        bpy.ops.object.modifier_apply(modifier=mod.name)
        operations.append('smooth')
    if a.detail:
        obj.data.update()
        for vertex in obj.data.vertices:
            displacement = noise.noise_vector(vertex.co * a.detail_frequency).x * a.detail
            vertex.co += vertex.normal * displacement
        obj.data.update()
        operations.append('surface_detail')
    if a.quadriflow:
        projection_target = obj.copy()
        projection_target.data = obj.data.copy()
        projection_target.name = obj.name + '_ProjectionTarget'
        bpy.context.scene.collection.objects.link(projection_target)
        projection_target.hide_render = True
        projection_target.hide_set(True)
        result = bpy.ops.object.quadriflow_remesh(target_faces=a.quadriflow, use_preserve_sharp=True, use_preserve_boundary=True, seed=0)
        if 'FINISHED' not in result or not obj.data.polygons:
            raise RuntimeError('QuadriFlow produced no faces')
        projection = obj.modifiers.new('Project onto source', 'SHRINKWRAP')
        projection.target = projection_target
        projection.wrap_method = 'NEAREST_SURFACEPOINT'
        operations.extend(['quadriflow', 'project_to_source'])
    if a.uv:
        activate(obj)
        bpy.ops.object.mode_set(mode='EDIT')
        bpy.ops.mesh.select_all(action='SELECT')
        bpy.ops.uv.smart_project(island_margin=0.02)
        bpy.ops.object.mode_set(mode='OBJECT')
        operations.append('smart_uv')
    if a.bevel:
        mod = obj.modifiers.new('Hard surface bevel', 'BEVEL')
        mod.width = a.bevel
        mod.segments = 3
        operations.append('bevel')
    if a.weighted_normals:
        mod = obj.modifiers.new('Weighted normals', 'WEIGHTED_NORMAL')
        mod.keep_sharp = True
        operations.append('weighted_normals')
    if a.subdivision:
        mod = obj.modifiers.new('Subdivision', 'SUBSURF')
        mod.levels = a.subdivision
        mod.render_levels = a.subdivision
        operations.append('subdivision')
    if instance:
        scatter_nodes(obj, instance, a.scatter_density, a.scatter_seed)
        operations.append('geometry_nodes_scatter')
    after = evaluate(obj)
    if after['faces'] == 0:
        raise RuntimeError('Modeling produced no evaluated geometry')
    report = {'schema_version': 1, 'source': str(source), 'input_object': original.name, 'output_object': obj.name, 'operations': operations, 'before': before, 'after': after, 'parameters': vars(a)}
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='.atlas-model-', dir=output.parent) as staging:
        temp_blend = Path(staging) / output.name
        temp_report = Path(staging) / report_path.name
        bpy.ops.file.pack_all()
        bpy.ops.wm.save_as_mainfile(filepath=str(temp_blend), relative_remap=False)
        temp_report.write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
        # Exclusive creation protects targets if another process races us.
        created = []
        try:
            for temp, dest in ((temp_blend, output), (temp_report, report_path)):
                with open(temp, 'rb') as src, open(dest, 'xb') as dst:
                    created.append(dest)
                    while chunk := src.read(1024 * 1024):
                        dst.write(chunk)
        except Exception:
            for dest in created:
                dest.unlink(missing_ok=True)
            raise
    print(json.dumps(report, indent=2))


if __name__ == '__main__':
    try:
        run()
    except Exception as exc:
        print(f'Modeling failed: {exc}', file=sys.stderr)
        raise



