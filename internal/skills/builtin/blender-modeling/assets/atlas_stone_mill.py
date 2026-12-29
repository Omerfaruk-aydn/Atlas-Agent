"""Build an original stone mill house from geometry (no reference image texture)."""
import argparse,json,math,os,random,sys,tempfile,shutil
from pathlib import Path
import bpy
from mathutils import Vector, noise
p=argparse.ArgumentParser(description=__doc__); p.add_argument('--output',required=True); p.add_argument('--seed',type=int,default=137); p.add_argument('--scale',type=float,default=1)
a=p.parse_args(sys.argv[sys.argv.index('--')+1:]); target=Path(a.output).resolve()
if target.exists(): raise FileExistsError(target)
if not math.isfinite(a.scale) or a.scale<=0: raise ValueError('scale must be positive')
target.parent.mkdir(parents=True,exist_ok=True); stage=Path(tempfile.mkdtemp(prefix='.stone-mill-',dir=target.parent)); rng=random.Random(a.seed)
try:
 bpy.ops.wm.read_factory_settings(use_empty=True)
 palette={'mortar':(.095,.082,.065),'stone0':(.085,.08,.068),'stone1':(.115,.102,.082),'stone2':(.065,.068,.06),'stone3':(.145,.125,.10),'wood':(.10,.065,.04),'roof0':(.12,.105,.085),'roof1':(.17,.145,.115),'leaf':(.075,.12,.045),'glass':(.8,.35,.08),'iron':(.055,.05,.04)}
 materials={}; batches={k:[[],[],[]] for k in palette}
 for name,color in palette.items():
  m=bpy.data.materials.new(name); m.use_nodes=True; bs=m.node_tree.nodes.get('Principled BSDF'); bs.inputs['Base Color'].default_value=(*color,1); bs.inputs['Roughness'].default_value=.88
  if name=='glass': bs.inputs['Emission Color'].default_value=(*color,1); bs.inputs['Emission Strength'].default_value=1.0
  if name.startswith('stone'):
   for kind in ('albedo','roughness','normal'):
    img=bpy.data.images.new(name+' '+kind,width=128,height=128); img.colorspace_settings.name='sRGB' if kind=='albedo' else 'Non-Color'; pixels=[]
    for yy in range(128):
     for xx in range(128):
      q=Vector((xx/21,yy/21,int(name[-1])*4)); f=noise.fractal(q,1,2,3); fine=noise.noise(q*3); moss=max(0,min(1,(noise.noise(q*.45+Vector((9,3,2)))-.15)*2))
      if kind=='albedo':
       factor=max(.55,min(1.4,1+.32*f+.12*fine)); pixels.extend((color[0]*factor*(1-.4*moss),color[1]*factor*(1-.15*moss)+.025*moss,color[2]*factor*(1-.4*moss),1))
      elif kind=='roughness':
       v=max(.4,min(.98,.84+.08*f+.04*fine)); pixels.extend((v,v,v,1))
      else:
       dx=noise.noise(q*3+Vector((.12,0,0)))-noise.noise(q*3-Vector((.12,0,0))); dy=noise.noise(q*3+Vector((0,.12,0)))-noise.noise(q*3-Vector((0,.12,0))); nv=Vector((-dx*.25,-dy*.25,1)).normalized(); pixels.extend((.5+nv.x*.5,.5+nv.y*.5,.5+nv.z*.5,1))
    img.pixels.foreach_set(pixels); img.filepath_raw=str(stage/(name+'-'+kind+'.png')); img.file_format='PNG'; img.save(); img.pack(); tex=m.node_tree.nodes.new('ShaderNodeTexImage'); tex.image=img; links=m.node_tree.links
    if kind=='albedo': links.new(tex.outputs['Color'],bs.inputs['Base Color'])
    elif kind=='roughness': links.new(tex.outputs['Color'],bs.inputs['Roughness'])
    else:
     nm=m.node_tree.nodes.new('ShaderNodeNormalMap'); links.new(tex.outputs['Color'],nm.inputs['Color']); links.new(nm.outputs['Normal'],bs.inputs['Normal'])
  materials[name]=m
 def mesh_add(name,vertices,faces):
  v,f,u=batches[name]; base=len(v); v.extend([tuple(a.scale*q for q in pt) for pt in vertices]); f.extend([tuple(base+j for j in face) for face in faces]);
  for face in faces: u.extend([(0,0),(1,0),(1,1),(.2,1)][:len(face)])
 def box(name,loc,size,rot_y=0):
  cx,cy,cz=loc; sx,sy,sz=[i/2 for i in size]; c=math.cos(rot_y); s=math.sin(rot_y)
  verts=[(cx+x*c+z*s,cy+y,cz-x*s+z*c) for x,y,z in [(-sx,-sy,-sz),(sx,-sy,-sz),(sx,sy,-sz),(-sx,sy,-sz),(-sx,-sy,sz),(sx,-sy,sz),(sx,sy,sz),(-sx,sy,sz)]]
  mesh_add(name,verts,[(0,3,2,1),(4,5,6,7),(0,1,5,4),(1,2,6,5),(2,3,7,6),(3,0,4,7)])
 # Recesses are left open in masonry; dark wall only behind openings.
 box('mortar',(0,0,2.05),(6.1,4.8,4.1))
 bpy.ops.mesh.primitive_cube_add(size=2); proto=bpy.context.object; mod=proto.modifiers.new('Chipped corners','BEVEL'); mod.width=.22; mod.segments=1; bpy.ops.object.modifier_apply(modifier=mod.name); points=[v.co.copy() for v in proto.data.vertices]; faces=[tuple(p.vertices) for p in proto.data.polygons]; bpy.data.objects.remove(proto,do_unlink=True)
 def stone(pos,size):
  x,y,z=pos; sx,sy,sz=size; wobble=[rng.uniform(.93,1.04) for _ in points]; sx*=rng.uniform(.8,1.1); verts=[(x+v.x*sx*w,y+v.y*sy*w,z+v.z*sz*w) for v,w in zip(points,wobble)]; mesh_add('stone'+str(rng.randrange(4)),verts,faces)
 # Rounded irregular fieldstones on four walls and both gables.
 for side in (-1,1):
  for row in range(17):
   z=.12+row*.235
   for col in range(18):
    x=-2.95+col*.345+(row%2)*.17+rng.uniform(-.035,.035)
    if x>3: continue
    if side==-1 and ((any(abs(x-w)<.66 and 1.56<z<3.24 for w in (-1.85,-.45,.95))) or (1.75<x<2.72 and z<2.1)): continue
    stone((x,side*2.42,z),(.18,rng.uniform(.08,.15),rng.uniform(.11,.145)))
  for row in range(10):
   z=4.1+row*.225; half=max(0,3.05*(1-(z-4.1)/2.25))
   x=-half+.15
   while x<half:
    stone((x,side*2.42,z),(.18,.1,.12)); x+=.35
 for side in (-1,1):
  for row in range(17):
   z=.12+row*.235
   for col in range(14):
    y=-2.2+col*.34+(row%2)*.17
    if y>2.3: continue
    if side==1 and abs(y)<.65 and 1.55<z<3.25: continue
    stone((side*3.08,y,z),(rng.uniform(.08,.15),.18,rng.uniform(.11,.145)))
 # Short protective eave beneath the front gable.
 box('wood',(0,-2.55,4.10),(6.25,.44,.12))
 for col in range(19): box('roof0',(-3.0+col*.33,-2.58,4.18),(.34,.48,.045))
 # A dark roof deck sits beneath individual tapered shingles.
 slope=math.atan2(2.25,3.3); roof_len=math.hypot(3.3,2.25)
 def shingle(side,t0,t1,y,width,kind):
  u=Vector((side*math.cos(slope),0,-math.sin(slope))); normal=Vector((side*math.sin(slope),0,math.cos(slope))); ridge=Vector((0,0,6.345))
  def point(t,yy,h): return tuple(ridge+u*t+Vector((0,yy,0))+normal*h)
  # Leading edge is 6 cm higher than the uphill edge.
  verts=[point(t0,y-width/2,.09),point(t0,y+width/2,.09),point(t1,y+width/2,.09),point(t1,y-width/2,.09),point(t0,y-width/2,.11),point(t0,y+width/2,.11),point(t1,y+width/2,.17),point(t1,y-width/2,.17)]
  mesh_add(kind,verts,[(4,5,6,7)])
  mesh_add('wood',verts,[(0,3,2,1),(0,1,5,4),(1,2,6,5),(2,3,7,6),(3,0,4,7)])
 for side in (-1,1):
  box('wood',(side*1.65,0,5.04),(roof_len,5.45,.14),side*slope)
  pitch=roof_len/15
  for row in range(15):
   for col in range(17):
    y=-2.55+col*.32+(row%2)*.16
    if y>2.7: continue
    shingle(side,row*pitch,(row+1)*pitch+.06,y,.315,'roof1' if rng.random()<.3 else 'roof0')
 box('wood',(0,0,6.38),(.18,5.6,.18))
 # Narrow infill stones between adjacent window openings.
 for x in (-1.15,.25):
  for j in range(7): stone((x,-2.42,1.62+j*.23),(.035,.10,.115))
 # Three inset warm windows and physically modeled 3x3 muntins.
 for x in (-1.85,-.45,.95):
  box('wood',(x,-2.43,2.4),(.92,.16,1.36)); box('glass',(x,-2.515,2.4),(.70,.035,1.12))
  for dx in (-.116,.116): box('wood',(x+dx,-2.55,2.4),(.035,.045,1.12))
  for dz in (-.187,.187): box('wood',(x,-2.55,2.4+dz),(.70,.045,.035))
  box('stone3',(x,-2.57,1.72),(1.05,.27,.12)); box('stone3',(x,-2.55,3.08),(1.05,.24,.14))
  # Fine shelving silhouettes behind the warm glass.
  for z in (2.12,2.38,2.64): box('wood',(x,-2.52,z),(.6,.03,.025))
 # Side window facing glTF +X.
 box('wood',(3.10,0,2.42),(.15,.86,1.30)); box('glass',(3.19,0,2.42),(.035,.68,1.08))
 for dy in (-.113,.113): box('wood',(3.22,dy,2.42),(.035,.035,1.08))
 for dz in (-.18,.18): box('wood',(3.22,0,2.42+dz),(.035,.68,.035))
 # Door, planks, threshold and canopy.
 box('wood',(2.23,-2.46,1.0),(.93,.20,1.95))
 for i in range(5): box('iron',(1.88+i*.17,-2.57,1),(.018,.025,1.85))
 for z in (.4,1.55): box('iron',(2.02,-2.6,z),(.38,.035,.055))
 box('stone3',(2.23,-2.59,.06),(1.15,.38,.12)); box('wood',(2.23,-2.69,2.10),(1.30,.70,.12))
 # Lantern beside the door.
 box('iron',(1.62,-2.61,1.78),(.12,.15,.24)); box('glass',(1.62,-2.65,1.58),(.18,.18,.24)); box('iron',(1.62,-2.65,1.44),(.24,.22,.05))
 # Stone chimney with individual stones and cap.
 box('mortar',(1.25,.8,6.05),(.63,.65,1.55))
 for row in range(7):
  for col in range(3): stone((1.03+col*.21,.45,5.36+row*.22),(.11,.07,.12))
 box('stone2',(1.25,.8,6.88),(.86,.86,.15))
 # Ivy foliage as small irregular faceted leaves, concentrated on right corner.
 for i in range(170):
  z=rng.uniform(.8,4.5); x=2.55+rng.gauss(0,.28); y=-2.58+rng.uniform(-.08,.03); r=rng.uniform(.035,.095)
  mesh_add('leaf',[(x-r,y,z),(x+r,y,z),(x+r*.2,y-.04,z+r*1.7),(x-r*.2,y-.02,z+r*.4)],[(0,1,2,3)])
 for name,(verts,faces,uvs) in batches.items():
  if not verts: continue
  mesh=bpy.data.meshes.new(name); mesh.from_pydata(verts,[],faces); mesh.update(); uv=mesh.uv_layers.new(name='UVMap')
  for i,val in enumerate(uvs): uv.data[i].uv=val
  obj=bpy.data.objects.new(name,mesh); bpy.context.scene.collection.objects.link(obj); obj.data.materials.append(materials[name])
 bpy.ops.wm.save_as_mainfile(filepath=str(stage/'stone-mill.blend'))
 bpy.ops.object.select_all(action='SELECT'); bpy.ops.export_scene.gltf(filepath=str(stage/'stone-mill.glb'),export_format='GLB',use_selection=True)
 (stage/'manifest.json').write_text(json.dumps({'schema_version':1,'asset_id':'stone-mill','file':'stone-mill.glb','units':'meters','coordinate_system':'glTF Y-up','source':{'provenance':'generated-original'},'seed':a.seed,'scale':a.scale},indent=2)+'\n'); os.rename(stage,target)
finally:
 if stage.exists(): shutil.rmtree(stage)






