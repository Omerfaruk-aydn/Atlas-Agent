export function createFairytaleSky(THREE, document) {
  const canvas=document.createElement('canvas');canvas.width=800;canvas.height=450;const c=canvas.getContext('2d'), image=c.createImageData(800,450);
  function hash(x,y){let n=Math.imul(x,374761393)+Math.imul(y,668265263);n=Math.imul(n^(n>>>13),1274126177);return ((n^(n>>>16))>>>0)/4294967295;}
  function noise(x,y){const ix=Math.floor(x),iy=Math.floor(y),a=x-ix,b=y-iy,u=a*a*(3-2*a),v=b*b*(3-2*b);return (hash(ix,iy)*(1-u)+hash(ix+1,iy)*u)*(1-v)+(hash(ix,iy+1)*(1-u)+hash(ix+1,iy+1)*u)*v;}
  function field(x,y){let n=0,w=.52;for(let k=0;k<5;k++){n+=noise(x,y)*w;x=x*2.03+7.2;y=y*2.01+3.1;w*=.5;}return n;}
  for(let y=0;y<450;y++)for(let x=0;x<800;x++){
    const u=x/800,v=y/450,wx=u*5,wy=v*4;
    const warp=field(wx+9,wy+2), n=field(wx+warp*1.3,wy+warp*.7), ridge=field(wx*1.8+3,wy*1.9+8);
    const coverage=Math.max(0,Math.min(1,(n*.75+ridge*.25-.51)*5.2)) * Math.max(0,1-Math.max(0,v-.77)*4);
    const base=[109+v*30,117+v*30,123+v*27],cloud=[167-v*13,171-v*11,171-v*10],shade=Math.max(0,Math.min(1,(n-.43)*7));
    const i=(y*800+x)*4;for(let k=0;k<3;k++)image.data[i+k]=Math.round(base[k]*(1-coverage)+cloud[k]*coverage*(.88+.12*shade));image.data[i+3]=255;
  }
  c.putImageData(image,0,0);const texture=new THREE.CanvasTexture(canvas);texture.colorSpace=THREE.SRGBColorSpace;return texture;
}
