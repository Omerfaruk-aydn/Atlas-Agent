"""Create deterministic UV-mapped river rock variants and budgeted GLBs."""
import argparse, json, math, os, sys, tempfile, shutil
from pathlib import Path
import bpy
from mathutils import noise, Vector

p=argparse.ArgumentParser(description=__doc__)
p.add_argument('--output',required=True)
p.add_argument('--seed',type=int,default=1729)
p.add_argument('--variants',type=int,default=3)
p.add_argument('--max-triangles',type=int,default=None)
a=p.parse_args(sys.argv[sys.argv.index('--')+1:])
target=Path(a.output).resolve()
if target.exists(): raise FileExistsError(f'Output exists: {target}')
if a.variants<3 or a.variants>32 or (a.max_triangles is not None and a.max_triangles<1): raise ValueError('Require 3-32 variants and a positive optional triangle budget')
target.parent.mkdir(parents=True,exist_ok=True)
stage=Path(tempfile.mkdtemp(prefix='.rocks-',dir=target.parent))
try:
 bpy.ops.wm.read_factory_settings(use_empty=True)
 mat=bpy.data.materials.new('River stone'); mat.use_nodes=True
 nt=mat.node_tree; bsdf=nt.nodes.get('Principled BSDF'); bsdf.inputs['Roughness'].default_value=.86
 # Bake procedural stone color to a reusable UV image so GLB contains real texture.
 im=bpy.data.images.new('Stone albedo',width=256,height=256)
 pixels=[]
 for y in range(256):
  for x in range(256):
   q=Vector((x/52,y/52,a.seed*.013)); n=noise.fractal(q,1,2,4); fine=noise.noise(q*3)
   v=max(.018,min(.16,.055+.045*n+.014*fine))
   moss=max(0.0,min(1.0,(noise.fractal(q*.6+Vector((13,8,4)),1,2,3)+.15)*4.0))
   pixels.extend((v*(1-.48*moss)+.018*moss,v*(1-.28*moss)+.11*moss,v*(1-.65*moss)+.012*moss,1))
 im.pixels.foreach_set(pixels); im.filepath_raw=str(stage/'stone-albedo.png'); im.file_format='PNG'; im.save(); im.pack()
 tex=nt.nodes.new('ShaderNodeTexImage'); tex.image=im; nt.links.new(tex.outputs['Color'],bsdf.inputs['Base Color'])
 for kind in ('roughness','normal'):
  image=bpy.data.images.new('Stone '+kind,width=256,height=256)
  image.colorspace_settings.name='Non-Color'
  values=[]
  for y in range(256):
   for x in range(256):
    q=Vector((x/18,y/18,a.seed*.013)); n=noise.noise(q)
    if kind=='roughness':
     v=max(.55,min(.98,.82+.10*n)); values.extend((v,v,v,1))
    else:
     dx=noise.noise(q+Vector((.06,0,0)))-noise.noise(q-Vector((.06,0,0)))
     dy=noise.noise(q+Vector((0,.06,0)))-noise.noise(q-Vector((0,.06,0)))
     normal=Vector((-dx*.45,-dy*.45,1)).normalized(); values.extend((normal.x*.5+.5,normal.y*.5+.5,normal.z*.5+.5,1))
  image.pixels.foreach_set(values); image.filepath_raw=str(stage/('stone-'+kind+'.png')); image.file_format='PNG'; image.save(); image.pack()
  node=nt.nodes.new('ShaderNodeTexImage'); node.image=image
  if kind=='roughness': nt.links.new(node.outputs['Color'],bsdf.inputs['Roughness'])
  else:
   normal_node=nt.nodes.new('ShaderNodeNormalMap'); nt.links.new(node.outputs['Color'],normal_node.inputs['Color']); nt.links.new(normal_node.outputs['Normal'],bsdf.inputs['Normal'])
 lods=[]
 for i in range(a.variants):
  bpy.ops.object.select_all(action='DESELECT')
  bpy.ops.mesh.primitive_ico_sphere_add(subdivisions=5,radius=1)
  obj=bpy.context.object; obj.name=f'RiverRock{i}'; obj.data.materials.append(mat)
  offset=Vector((a.seed*.017+i*7.31,i*4.1,a.seed*.023))
  for v in obj.data.vertices:
   q=v.co.normalized(); coarse=noise.fractal(q*1.7+offset,1,2,3); fine=noise.fractal(q*5+offset,1,2,3)
   # Thin fracture strata and local cavities, softened at weathered edges.
   layer=abs(math.sin((q.z+.11*coarse)*13+i)); groove=max(0, .16-layer)*.28
   pit=max(0,noise.noise(q*3.8+offset)-.32)*.24
   radius=1+.19*coarse+.055*fine-groove-pit
   v.co=Vector((q.x*radius*(.65+.07*i),q.y*radius*(.48+.04*i),q.z*radius*.38))
  obj.data.update()
  for face in obj.data.polygons: face.use_smooth=True
  bpy.ops.object.mode_set(mode='EDIT'); bpy.ops.mesh.select_all(action='SELECT'); bpy.ops.uv.smart_project(island_margin=.02); bpy.ops.object.mode_set(mode='OBJECT')
  obj.data.calc_loop_triangles(); count=len(obj.data.loop_triangles)
  if a.max_triangles is not None and count>a.max_triangles: raise ValueError(f'Triangle budget exceeded: {count}')
  filename=f'rock-{i}.glb'; bpy.ops.export_scene.gltf(filepath=str(stage/filename),export_format='GLB',use_selection=True)
  lods.append({'file':filename,'triangles':count,'bytes':(stage/filename).stat().st_size,'seed':a.seed+i})
 bpy.ops.wm.save_as_mainfile(filepath=str(stage/'rocks.blend'),relative_remap=False)
 (stage/'manifest.json').write_text(json.dumps({'schema_version':1,'asset_id':'river-rocks','provenance':'generated-original','units':'meters','coordinate_system':'glTF Y-up','max_triangles':a.max_triangles,'variants':lods},indent=2)+'\n')
 os.rename(stage,target)
finally:
 if stage.exists(): shutil.rmtree(stage)





