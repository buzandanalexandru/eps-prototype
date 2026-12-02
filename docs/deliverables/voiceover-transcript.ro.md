# EPS, demo video: textul vocii din off (română)

Citește fiecare bloc peste scena lui. Orele de început sunt cele din `demo-out/rough-cut.mp4` (`demo-out/timeline.txt`). Cifrele sunt cele de pe `/scale`, cu etichetele lor: **Măsurat** (k6 pe un singur pod), **Simulat** (repetiția din producție), **Calculat** (aritmetică pornind de la cifrele măsurate). Numele de companii, evenimente și persoane rămân netraduse. Româna se vorbește cam cu 10% mai lent decât engleza, așa că blocurile sunt puțin mai scurte decât în varianta engleză.

## 0:00 · Deschidere (19 s)

Astăzi, un bilet NIBIRU e un PDF pe nume. Nu-l poți da unui prieten, speculanții vând copii, iar ziua punerii în vânzare e o cursă de refresh. Acesta este EPS: o platformă de ticketing deschisă oricărui organizator, cu NIBIRU ca organizator numărul unu. Tot ce vedeți rulează pe prototipul live, cu date demonstrative și plăți simulate.

## 0:19 · Actul 1: un organizator creează un festival cu AI (38 s)

Un organizator nou scrie o singură propoziție. Claude schițează evenimentul, categoriile de bilete, prețurile și un magazin tematic, dar doar ca ciornă: nimic nu devine public până nu verifică un om. Am scurtat așteptarea, iar cronometrul arată asta. O ajustare în editor, publicare, și magazinul e live, în română și engleză. Fiecare preț e prețul final, deci niciun comision nu apare la plată.

## 0:57 · Actul 2: ziua punerii în vânzare (62 s)

Ziua punerii în vânzare e momentul în care ticketingul cedează. Aceasta e o repetiție pe sistemul real din producție: o mie de fani simulați, o sută de boți, iar procesatorul de plăți A e oprit în primele patruzeci și cinci de secunde. Fanii așteaptă într-o coadă corectă, cu permise semnate, așa că nimeni nu sare rândul. Când procesatorul A cade, panoul semnalează problema, iar plățile trec singure la procesatorul B; în repetiția completă din producție, nouăzeci și șapte la sută dintre comenzile la care s-a apăsat „Plătește” au trecut. Boții sunt semnalați; fanii reali, nu. Iar când un fan cumpără prin linkul și codul unui influencer, clasamentul organizatorului se actualizează într-o secundă.

## 1:59 · Actul 3: seara fanului (86 s)

Pentru fan, concierge-ul AI transformă „un weekend pentru patru” într-un coș, doar cu prețuri reale. Prietenii cumpără împreună: fiecare își plătește partea dintr-un link, iar un loc neplătit se întoarce la vânzare la termen, fără să fie taxat cineva. Biletele sunt coduri care se schimbă, deci o captură de ecran nu valorează nimic. Nu mai poți merge? Revinzi în EPS, la prețul nominal. În clipa în care se vinde, codul vechi e refuzat la intrare, iar cel nou al cumpărătorului e valid. Fără speculanți, fără copii.

## 3:25 · Pe lângă: de ce ar trece organizatorii la EPS (41 s)

În jurul acestui nucleu: upgrade-uri la care plătești doar diferența, magazine pentru parteneri cu cod de acces, pe aceeași capacitate, webhook-uri semnate și un marketplace pentru toți organizatorii. Și pentru că următorul cumpărător de bilete poate fi un asistent AI, EPS vorbește MCP: un asistent găsește evenimentul și îi dă fanului un coș în magazinul organizatorului.

## 4:06 · Cât de departe merge (37 s)

Măsurat pe un singur pod: sala de așteptare a dus trei sute de cereri pe secundă, fără nicio eroare. Cu procesatorul A oprit în timpul testului, toate cele nouă sute una de comenzi au fost plătite, niciuna de două ori. N-am rulat o sută de mii de clienți. Calculat din aceste cifre, primele limite sunt Redis și Postgres, iar coada sigură golește o sută de mii de fani în aproximativ treisprezece minute.

## 4:43 · Final (12 s)

Construit în patruzeci și opt de ore, de un singur om și o echipă de agenți AI, fiecare pas verificat adversarial înainte de livrare. EPS: deschis oricărui organizator, corect cu fiecare fan.
