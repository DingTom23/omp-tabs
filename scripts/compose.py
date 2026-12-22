"""Original OMP Tabs earcons. Run with Python + numpy + scipy to rebuild the WAV files."""
from pathlib import Path
from math import pi
import numpy as np
from scipy.signal import butter, sosfilt, fftconvolve
from scipy.io.wavfile import write

RATE = 48000
ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "sounds"
OUT.mkdir(exist_ok=True)
rng = np.random.default_rng(1729)
def timeline(seconds):
    return np.arange(round(seconds*RATE)) / RATE

def voice(key, velocity, length, pan, tint):
    # Felt mallet, a warm wooden resonator and two gently detuned glass tines.
    t = timeline(length)
    hz = 440 * 2**((key-69)/12)
    stretch = (587 / hz)**.16
    phase = 2*pi*hz*(t + .000051*(1-np.exp(-t/.014)))
    x = np.zeros_like(t)
    for ratio,level,tau,rise in [
        (.5,.31,.118,.009), (1,1,.165,.0055), (1.0024,.29,.128,.006),
        (2.001,.24,.096,.0034), (3.012,.093,.074,.002),
        (4.043,.036,.054,.0025), (2.71,.058,.038,.0018),
        (5.39,.027,.021,.0013), (6.98,.010,.023,.0019)]:
        e=(1-np.exp(-t/rise))**2 * np.exp(-t/(tau*stretch))
        x += level * (tint if ratio>1.5 else 1) * e * np.sin(phase*ratio+.17*np.sin(phase*2)*np.exp(-t/.018))
    felt=sosfilt(butter(2,[650,4600],fs=RATE,output="sos",btype="bandpass"),rng.normal(size=len(t)))
    x += .06*felt * (1-np.exp(-t/.0017))**2 * np.exp(-t/.012)
    x *= np.clip((length-t)/.11,0,1)**2
    return velocity * x[:,None]*np.sqrt([1-pan,1+pan])

def room(audio):
    # Compact, diffuse early reflections. The dry center survives a mono speaker.
    wet=np.zeros_like(audio)
    for c in range(2):
        t=timeline(.6)
        ir=rng.normal(size=len(t))*np.exp(-t/.093)*np.clip((t-.018)/.037,0,1)
        ir=sosfilt(butter(2,[360,4900],fs=RATE,btype="bandpass",output="sos"),ir)
        ir*=.087/np.linalg.norm(ir)
        for ms,amp in [(18+5*c,.076),(39-5*c,.045),(68+9*c,.029)]:
            ir[round(ms*.001*RATE)]+=amp
        wet[:,c]=fftconvolve(audio[:,1-c],ir)[:len(audio)]
    return audio+wet

def compose(name,score,seconds,tint,peak):
    t=timeline(seconds)
    track=np.zeros((len(t),2))
    for at,note,vol,pan in score:
        i=round(at*RATE)
        track[i:]+=voice(note,vol,seconds-at,pan,tint)
    track=room(track)
    track*=np.sin(.5*pi*np.clip((seconds-t)/.115,0,1))[:,None]**2
    track*=10**(peak/20)/np.abs(track).max()
    print(name, len(track)/RATE,"s",round(20*np.log10(np.abs(track).max()),1),"dBFS",round(20*np.log10(np.sqrt(np.mean(track**2))),1),"rms")
    save(OUT/f"{name}.wav",track)
    return track

def save(path,track):
    sig=np.rint(track*32767+rng.triangular(-1,0,1,size=track.shape)).clip(-32767,32767).astype("<i2")
    sig[0]=sig[-1]=0
    write(path,RATE,sig)

done=compose("complete",[(0,74,.91,-.14),(.153,81,.80,.15)],.94,.86,-11.5)
ask=compose("ask",[(0,69,.73,-.17),(.123,74,.76,0),(.338,76,.92,.17)],1.16,1.16,-10)
error=compose("error",[(0,62,.90,.12),(.195,59,1,-.09)],1.04,.69,-9.5)
gap=np.zeros((round(.42*RATE),2))
save(ROOT/"OMP-chimes.wav",np.concatenate((done,gap,ask,gap,error)))
