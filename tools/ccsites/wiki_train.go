package main

// Articles for fine-tuning data collection (scripts/finetune), never used by tools/ccsuite/cases:
// the suite's Velmora page stays out of training, so its summary case stays a fair test.
func init() {
	for _, a := range []article{
		{Title: "Drennick", Lead: "Drennick is a river port on the Calder estuary in the province of Westmark. " +
			"It was granted a royal charter in 1402 and had a population of 27,800 at the last census. " +
			"The town is known for its rope works, the Lantern Quay, and the Night of Oars regatta held every June.",
			Sections: []section{
				{"History", []string{"Fishermen settled the estuary mouth in the 900s. The charter of 1402 let Drennick hold a weekly market and levy tolls on river barges. " +
					"Rope making began in 1540 to supply the navy's yards downstream and employed a third of the town by 1700. A flood in 1789 swept away the old timber quays, which were rebuilt in stone."}},
				{"Geography", []string{"Drennick stands on a chalk bluff 30 metres above the Calder, which is 600 metres wide at the town. The marshes to the east are a bird reserve, home to the rare grey bittern."}},
				{"Economy", []string{"The last rope works closed in 1974 and is now a museum. The port handles grain and timber, and the regatta draws about 40,000 visitors a year."}},
				{"Notable people", []string{"The engineer Hester Vale (1811–1890), who designed the Lantern Quay's iron lighthouse, was born in the town."}},
			}},
		{Title: "Ostrafell", Lead: "Ostrafell is a mountain village in the Skarn Range, at 1,140 metres the highest permanent settlement in the region. " +
			"It was first recorded in 1566 and has 2,150 residents. The village is known for its slate roofs, its cheese caves and the Winter Bell fair each January.",
			Sections: []section{
				{"History", []string{"Shepherds from the lowlands founded the village as a summer camp. A slate quarry opened in 1702, and the village grew to 4,000 people before the quarry closed in 1911."}},
				{"Geography", []string{"The village lies in a high bowl below Mount Teller, which rises to 2,480 metres. Snow covers the ground from November to April, and the only road was paved in 1958."}},
				{"Economy", []string{"Cheese aged in the old quarry tunnels, sold as Fell Blue, is the main export. Skiing on the north slope began in 1964 and now brings most of the winter income."}},
				{"Culture", []string{"At the Winter Bell fair the villagers ring a bronze bell cast in 1621 to mark the return of the sun over the ridge."}},
			}},
		{Title: "Pellmarsh", Lead: "Pellmarsh is a market town on the edge of the Fenwold, a wide plain of drained wetland. " +
			"It was founded in 1189 by monks of the Abbey of St Wenna and has 18,600 residents. The town is known for its windmills, eel pie and the Lamp Walk held each November.",
			Sections: []section{
				{"History", []string{"The monks began draining the marsh in 1189 and built the first of the town's windmills in 1243. After the abbey closed in 1538, the town passed to the Corran family, who built the brick market hall in 1611."}},
				{"Geography", []string{"Pellmarsh sits only 2 metres above sea level. Fourteen windmills once pumped water from the fields; five still stand, and the Great Mill turns on summer Sundays."}},
				{"Economy", []string{"Sugar beet and potatoes are the main crops. The weekly market has run every Thursday since 1214."}},
				{"Culture", []string{"During the Lamp Walk, townspeople carry paper lanterns along the old dyke to the abbey ruins in memory of the 1607 flood."}},
			}},
		{Title: "Callowsound", Lead: "Callowsound is an island town in the Merrow Isles, reached by a 40-minute ferry from the mainland. " +
			"It was settled in 1730 by whalers and has 5,400 residents. The town is known for its painted houses, puffin colonies and the Herring Festival held every August.",
			Sections: []section{
				{"History", []string{"Whalers from the north built the first harbour in 1730. Whaling ended in 1868, and the town turned to herring, which it salted and shipped south until the 1950s."}},
				{"Geography", []string{"The island is 11 kilometres long. Its western cliffs, up to 190 metres high, hold one of the largest puffin colonies in the Merrow Isles."}},
				{"Economy", []string{"Tourism and lobster fishing are the main trades today. The ferry runs four times a day in summer and twice a day in winter."}},
				{"Notable people", []string{"The novelist Ruth Akerley (1902–1979) wrote her island trilogy in a house on Harbour Row."}},
			}},
	} {
		articles[a.Title] = a
	}
}
